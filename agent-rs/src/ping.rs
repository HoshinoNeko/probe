use std::net::{TcpStream, ToSocketAddrs};
use std::thread;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use serde::{Deserialize, Serialize};

#[derive(Clone, Deserialize)]
pub struct PingTarget {
    pub id: i64,
    pub isp: String,
    pub name: String,
    pub host: String,
    pub port: u32,
    #[allow(dead_code)]
    pub method: String,
}

#[derive(Serialize)]
pub struct PingResult {
    pub id: i64,
    pub isp: String,
    pub name: String,
    pub avg: f64,
    pub min: f64,
    pub max: f64,
    pub loss: f64,
    pub to: bool,
}

#[derive(Serialize)]
pub struct PingBatchPayload {
    pub t: &'static str,
    pub ts: i64,
    pub res: Vec<PingResult>,
}

pub fn run_batch(targets: &[PingTarget], count: u32) -> PingBatchPayload {
    let cnt = count.max(1);
    let mut handles = Vec::with_capacity(targets.len());

    for t in targets.iter().cloned() {
        let h = thread::Builder::new()
            .stack_size(128 * 1024)
            .spawn(move || probe_one(t, cnt));
        if let Ok(handle) = h {
            handles.push(handle);
        }
    }

    let mut res = Vec::with_capacity(handles.len());
    for h in handles {
        if let Ok(r) = h.join() {
            res.push(r);
        }
    }

    let ts = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0);

    PingBatchPayload {
        t: "ping",
        ts,
        res,
    }
}

fn probe_one(spec: PingTarget, count: u32) -> PingResult {
    let port = if spec.port == 0 { 443 } else { spec.port as u16 };
    let resolved = (spec.host.as_str(), port)
        .to_socket_addrs()
        .ok()
        .and_then(|mut it| it.next());

    let Some(addr) = resolved else {
        return PingResult {
            id: spec.id,
            isp: spec.isp,
            name: spec.name,
            avg: 0.0,
            min: 0.0,
            max: 0.0,
            loss: 100.0,
            to: true,
        };
    };

    let mut rtts = Vec::with_capacity(count as usize);
    for _ in 0..count {
        let start = Instant::now();
        if TcpStream::connect_timeout(&addr, Duration::from_millis(2500)).is_ok() {
            rtts.push(start.elapsed().as_secs_f64() * 1000.0);
        }
        thread::sleep(Duration::from_millis(150));
    }

    if rtts.is_empty() {
        return PingResult {
            id: spec.id,
            isp: spec.isp,
            name: spec.name,
            avg: 0.0,
            min: 0.0,
            max: 0.0,
            loss: 100.0,
            to: true,
        };
    }

    let mut min_ms = rtts[0];
    let mut max_ms = rtts[0];
    let mut sum_ms = 0.0;
    for &v in &rtts {
        sum_ms += v;
        if v < min_ms {
            min_ms = v;
        }
        if v > max_ms {
            max_ms = v;
        }
    }
    let avg = (sum_ms / rtts.len() as f64 * 10.0).round() / 10.0;
    let loss = (((count as usize - rtts.len()) as f64 / count as f64) * 1000.0).round() / 10.0;

    PingResult {
        id: spec.id,
        isp: spec.isp,
        name: spec.name,
        avg,
        min: (min_ms * 10.0).round() / 10.0,
        max: (max_ms * 10.0).round() / 10.0,
        loss,
        to: false,
    }
}
