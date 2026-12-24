mod collector;
mod ping;
mod ws;

use std::collections::VecDeque;
use std::env;
use std::sync::{mpsc, Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use hmac::{Hmac, Mac};
use serde::{Deserialize, Serialize};
use sha2::Sha256;

use crate::collector::Collector;
use crate::ping::PingTarget;
use crate::ws::{hex_encode, WsClient};

type HmacSha256 = Hmac<Sha256>;

const VERSION: &str = "1.0.0-rs";
const BACKFILL_CAP: usize = 150;

#[derive(Clone, Deserialize)]
struct AgentConfig {
    #[serde(default = "default_report_sec")]
    report_sec: u32,
    #[serde(default = "default_ping_sec")]
    ping_sec: u32,
    #[serde(default = "default_ping_cnt")]
    ping_cnt: u32,
    #[serde(default)]
    net_exclude: Vec<String>,
    #[serde(default)]
    targets: Vec<PingTarget>,
}

fn default_report_sec() -> u32 { 2 }
fn default_ping_sec() -> u32 { 60 }
fn default_ping_cnt() -> u32 { 10 }

impl Default for AgentConfig {
    fn default() -> Self {
        Self {
            report_sec: 2,
            ping_sec: 60,
            ping_cnt: 10,
            net_exclude: Vec::new(),
            targets: Vec::new(),
        }
    }
}

#[derive(Deserialize)]
struct ServerMsg {
    t: String,
    #[serde(default)]
    nonce: String,
    #[serde(default)]
    ok: bool,
    #[serde(default)]
    msg: String,
    cfg: Option<AgentConfig>,
}

#[derive(Serialize)]
struct HelloMsg<'a> {
    t: &'static str,
    uuid: &'a str,
    v: &'static str,
}

#[derive(Serialize)]
struct AuthMsg<'a> {
    t: &'static str,
    uuid: &'a str,
    nonce: &'a str,
    ts: i64,
    hmac: String,
}

fn compute_hmac(secret: &str, uuid: &str, nonce: &str, ts: i64) -> String {
    let mut mac = HmacSha256::new_from_slice(secret.as_bytes()).expect("hmac key");
    let data = format!("{}|{}|{}", uuid, nonce, ts);
    mac.update(data.as_bytes());
    hex_encode(&mac.finalize().into_bytes())
}

fn main() {
    if env::args().nth(1).as_deref() == Some("version") {
        println!("probe-agent {}", VERSION);
        return;
    }

    let server = env::var("PROBE_SERVER").unwrap_or_default().trim().to_string();
    let uuid = env::var("PROBE_UUID").unwrap_or_default().trim().to_string();
    let secret = env::var("PROBE_SECRET").unwrap_or_default().trim().to_string();
    let fingerprint = env::var("PROBE_TLS_FINGERPRINT")
        .ok()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty());
    let insecure = env::var("PROBE_INSECURE")
        .map(|s| s.eq_ignore_ascii_case("true"))
        .unwrap_or(false);

    if server.is_empty() || uuid.is_empty() || secret.is_empty() {
        eprintln!("PROBE_SERVER, PROBE_UUID, and PROBE_SECRET are required");
        std::process::exit(1);
    }

    eprintln!(
        "[probe-agent-rs] starting version={} server={} uuid={}",
        VERSION, server, uuid
    );

    let shared_cfg = Arc::new(Mutex::new(AgentConfig::default()));
    let (ping_tx, ping_rx) = mpsc::sync_channel::<String>(4);

    // Lightweight background ping thread (128KB stack)
    {
        let cfg_ref = Arc::clone(&shared_cfg);
        thread::Builder::new()
            .name("ping".into())
            .stack_size(128 * 1024)
            .spawn(move || {
                thread::sleep(Duration::from_secs(5));
                loop {
                    let (targets, count, interval) = {
                        let g = cfg_ref.lock().unwrap();
                        (g.targets.clone(), g.ping_cnt, g.ping_sec.max(15))
                    };
                    if !targets.is_empty() {
                        let batch = ping::run_batch(&targets, count);
                        if let Ok(json) = serde_json::to_string(&batch) {
                            let _ = ping_tx.try_send(json);
                        }
                    }
                    thread::sleep(Duration::from_secs(interval as u64));
                }
            })
            .expect("spawn ping thread");
    }

    let mut collector = Collector::new();
    let mut backfill: VecDeque<String> = VecDeque::with_capacity(BACKFILL_CAP);
    let mut backoff = Duration::from_secs(1);

    loop {
        match run_session(
            &server,
            &uuid,
            &secret,
            fingerprint.as_deref(),
            insecure,
            &mut collector,
            &shared_cfg,
            &ping_rx,
            &mut backfill,
        ) {
            Ok(()) => backoff = Duration::from_secs(1),
            Err(e) => {
                eprintln!("[probe-agent-rs] disconnected ({}), retry in {:?}", e, backoff);
                // Keep collecting one metric snapshot while offline
                let mut m = collector.collect_metric();
                m.bf = true;
                if let Ok(s) = serde_json::to_string(&m) {
                    if backfill.len() >= BACKFILL_CAP {
                        backfill.pop_front();
                    }
                    backfill.push_back(s);
                }
                thread::sleep(backoff);
                backoff = (backoff * 2).min(Duration::from_secs(60));
            }
        }
    }
}

#[allow(clippy::too_many_arguments)]
fn run_session(
    server: &str,
    uuid: &str,
    secret: &str,
    fingerprint: Option<&str>,
    insecure: bool,
    collector: &mut Collector,
    shared_cfg: &Arc<Mutex<AgentConfig>>,
    ping_rx: &mpsc::Receiver<String>,
    backfill: &mut VecDeque<String>,
) -> std::io::Result<()> {
    let mut ws = WsClient::connect(server, "/agent/ws", fingerprint, insecure)?;

    // 1. Hello
    let hello = serde_json::to_string(&HelloMsg { t: "hello", uuid, v: VERSION })
        .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
    ws.send_text(&hello)?;

    // 2. Challenge
    let raw = ws
        .recv_text(Duration::from_secs(10))?
        .ok_or_else(|| std::io::Error::new(std::io::ErrorKind::TimedOut, "challenge timeout"))?;
    let msg: ServerMsg = serde_json::from_str(&raw)
        .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
    if msg.t != "challenge" || msg.nonce.is_empty() {
        return Err(std::io::Error::new(std::io::ErrorKind::Other, "expected challenge"));
    }

    // 3. Auth HMAC
    let now_unix = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0);
    let auth = serde_json::to_string(&AuthMsg {
        t: "auth",
        uuid,
        nonce: &msg.nonce,
        ts: now_unix,
        hmac: compute_hmac(secret, uuid, &msg.nonce, now_unix),
    })
    .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
    ws.send_text(&auth)?;

    // 4. Auth result + initial config
    let raw = ws
        .recv_text(Duration::from_secs(10))?
        .ok_or_else(|| std::io::Error::new(std::io::ErrorKind::TimedOut, "auth_ok timeout"))?;
    let res: ServerMsg = serde_json::from_str(&raw)
        .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
    if res.t != "auth_ok" || !res.ok {
        return Err(std::io::Error::new(
            std::io::ErrorKind::PermissionDenied,
            format!("auth rejected: {}", res.msg),
        ));
    }
    if let Some(cfg) = res.cfg {
        collector.set_net_excludes(cfg.net_exclude.clone());
        *shared_cfg.lock().unwrap() = cfg;
    }
    eprintln!("[probe-agent-rs] connected and authenticated to {}", server);

    // 5. Send StaticInfo & flush backfill
    let si = collector.collect_static();
    if let Ok(s) = serde_json::to_string(&si) {
        ws.send_text(&s)?;
    }
    let mut last_static = Instant::now();

    while let Some(bf) = backfill.pop_front() {
        ws.send_text(&bf)?;
    }

    // 6. Steady-state loop: poll incoming WS config/ping frames with small timeout, send metrics every report_sec
    let mut last_metric = Instant::now();
    loop {
        let report_interval = {
            let g = shared_cfg.lock().unwrap();
            Duration::from_secs(g.report_sec.max(1) as u64)
        };

        let elapsed = last_metric.elapsed();
        let wait = if elapsed >= report_interval {
            Duration::from_millis(10)
        } else {
            (report_interval - elapsed).min(Duration::from_millis(500))
        };

        if let Some(incoming) = ws.recv_text(wait)? {
            if let Ok(smsg) = serde_json::from_str::<ServerMsg>(&incoming) {
                if smsg.t == "cfg" {
                    if let Some(cfg) = smsg.cfg {
                        collector.set_net_excludes(cfg.net_exclude.clone());
                        *shared_cfg.lock().unwrap() = cfg;
                        eprintln!("[probe-agent-rs] applied updated config");
                    }
                }
            }
        }

        while let Ok(ping_json) = ping_rx.try_recv() {
            ws.send_text(&ping_json)?;
        }

        if last_metric.elapsed() >= report_interval {
            let mut m = collector.collect_metric();
            if let Ok(json) = serde_json::to_string(&m) {
                if let Err(e) = ws.send_text(&json) {
                    m.bf = true;
                    if let Ok(bf_json) = serde_json::to_string(&m) {
                        if backfill.len() >= BACKFILL_CAP {
                            backfill.pop_front();
                        }
                        backfill.push_back(bf_json);
                    }
                    return Err(e);
                }
            }
            last_metric = Instant::now();
        }

        if last_static.elapsed() >= Duration::from_secs(1800) {
            let si = collector.collect_static();
            if let Ok(s) = serde_json::to_string(&si) {
                ws.send_text(&s)?;
            }
            last_static = Instant::now();
        }
    }
}
