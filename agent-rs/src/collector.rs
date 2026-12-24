use std::collections::HashSet;
use std::ffi::{CStr, CString};
use std::fs::{self, File};
use std::io::{Read, Write};
use std::net::{SocketAddr, TcpStream, ToSocketAddrs};
use std::path::Path;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use serde::Serialize;

const EXCLUDED_FS: &[&str] = &[
    "tmpfs", "devtmpfs", "overlay", "squashfs", "proc", "sysfs", "cgroup", "cgroup2",
    "devpts", "mqueue", "hugetlbfs", "debugfs", "tracefs", "fusectl", "pstore", "autofs",
    "securityfs", "configfs", "ramfs", "nsfs", "efivarfs", "bpf", "selinuxfs", "rpc_pipefs",
];

#[derive(Serialize)]
pub struct StaticPayload {
    pub t: &'static str,
    pub os_id: String,
    pub os_name: String,
    pub kernel: String,
    pub arch: String,
    pub virt: String,
    pub cpu_model: String,
    pub cores: u32,
    pub mem_total: u64,
    pub disk_total: u64,
    pub has_v4: bool,
    pub has_v6: bool,
    pub v4: String,
    pub v6: String,
    pub boot_id: String,
}

#[derive(Serialize)]
pub struct MetricPayload {
    pub t: &'static str,
    pub ts: i64,
    pub cpu: f64,
    pub mem_u: u64,
    pub mem_t: u64,
    pub swap_u: u64,
    pub swap_t: u64,
    pub disk_u: u64,
    pub disk_t: u64,
    pub l1: f64,
    pub l5: f64,
    pub l15: f64,
    pub rx_bps: u64,
    pub tx_bps: u64,
    pub rx_tot: u64,
    pub tx_tot: u64,
    pub up: u64,
    pub boot_id: String,
    pub bf: bool,
}

pub struct Collector {
    proc_dir: String,
    etc_dir: String,
    boot_id: String,
    exclude_prefixes: Vec<String>,
    buf: String,

    prev_cpu_total: u64,
    prev_cpu_idle: u64,
    has_prev_cpu: bool,

    prev_net_at: Option<Instant>,
    prev_rx: u64,
    prev_tx: u64,

    last_disk_at: Option<Instant>,
    last_disk_used: u64,
    last_disk_total: u64,
}

impl Collector {
    pub fn new() -> Self {
        let proc_dir = std::env::var("HOST_PROC").unwrap_or_else(|_| "/proc".to_string());
        let etc_dir = std::env::var("HOST_ETC").unwrap_or_else(|_| "/etc".to_string());
        let boot_id = fs::read_to_string(format!("{}/sys/kernel/random/boot_id", proc_dir))
            .map(|s| s.trim().to_string())
            .unwrap_or_default();

        let mut c = Self {
            proc_dir,
            etc_dir,
            boot_id,
            exclude_prefixes: vec![
                "lo", "docker", "veth", "br-", "virbr", "tun", "tap", "wg", "tailscale",
                "flannel", "cni", "kube",
            ]
            .into_iter()
            .map(String::from)
            .collect(),
            buf: String::with_capacity(4096),
            prev_cpu_total: 0,
            prev_cpu_idle: 0,
            has_prev_cpu: false,
            prev_net_at: None,
            prev_rx: 0,
            prev_tx: 0,
            last_disk_at: None,
            last_disk_used: 0,
            last_disk_total: 0,
        };
        let _ = c.read_cpu_usage();
        c
    }

    pub fn set_net_excludes(&mut self, prefixes: Vec<String>) {
        if !prefixes.is_empty() {
            self.exclude_prefixes = prefixes.into_iter().map(|s| s.to_ascii_lowercase()).collect();
        }
    }

    fn read_file_buf(&mut self, path: &str) -> bool {
        self.buf.clear();
        match File::open(path).and_then(|mut f| f.read_to_string(&mut self.buf)) {
            Ok(_) => true,
            Err(_) => false,
        }
    }

    pub fn collect_static(&mut self) -> StaticPayload {
        let (os_id, os_name) = self.read_os_release();
        let (kernel, arch) = read_uname();
        let (cpu_model, cores) = self.read_cpu_info();
        let (_, mem_total, _, _) = self.read_meminfo();
        let (_, disk_total) = self.read_disk(true);
        let virt = detect_virt();

        let (has_v4, v4) = detect_ip_stack("api4.ipify.org", false);
        let (has_v6, v6) = detect_ip_stack("api6.ipify.org", true);

        StaticPayload {
            t: "static",
            os_id,
            os_name,
            kernel,
            arch,
            virt,
            cpu_model,
            cores,
            mem_total,
            disk_total,
            has_v4,
            has_v6,
            v4,
            v6,
            boot_id: self.boot_id.clone(),
        }
    }

    pub fn collect_metric(&mut self) -> MetricPayload {
        let ts = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_millis() as i64)
            .unwrap_or(0);

        let cpu = self.read_cpu_usage();
        let (mem_u, mem_t, swap_u, swap_t) = self.read_meminfo();
        let (disk_u, disk_t) = self.read_disk(false);
        let (l1, l5, l15) = self.read_loadavg();
        let up = self.read_uptime();
        let (rx_tot, tx_tot) = self.read_net_dev();

        let now = Instant::now();
        let mut rx_bps = 0u64;
        let mut tx_bps = 0u64;
        if let Some(prev_at) = self.prev_net_at {
            let dt = now.duration_since(prev_at).as_secs_f64();
            if dt > 0.1 {
                if rx_tot >= self.prev_rx {
                    rx_bps = ((rx_tot - self.prev_rx) as f64 / dt) as u64;
                }
                if tx_tot >= self.prev_tx {
                    tx_bps = ((tx_tot - self.prev_tx) as f64 / dt) as u64;
                }
            }
        }
        self.prev_net_at = Some(now);
        self.prev_rx = rx_tot;
        self.prev_tx = tx_tot;

        MetricPayload {
            t: "metric",
            ts,
            cpu: (cpu * 100.0).round() / 100.0,
            mem_u,
            mem_t,
            swap_u,
            swap_t,
            disk_u,
            disk_t,
            l1,
            l5,
            l15,
            rx_bps,
            tx_bps,
            rx_tot,
            tx_tot,
            up,
            boot_id: self.boot_id.clone(),
            bf: false,
        }
    }

    fn read_cpu_usage(&mut self) -> f64 {
        let path = format!("{}/stat", self.proc_dir);
        if !self.read_file_buf(&path) {
            return 0.0;
        }
        let Some(first) = self.buf.lines().next() else {
            return 0.0;
        };
        let mut parts = first.split_whitespace();
        if parts.next() != Some("cpu") {
            return 0.0;
        }
        let vals: Vec<u64> = parts.filter_map(|s| s.parse().ok()).collect();
        if vals.len() < 4 {
            return 0.0;
        }
        let total: u64 = vals.iter().sum();
        let idle = vals[3] + vals.get(4).copied().unwrap_or(0);

        let pct = if self.has_prev_cpu && total > self.prev_cpu_total {
            let dt = (total - self.prev_cpu_total) as f64;
            let di = idle.saturating_sub(self.prev_cpu_idle) as f64;
            ((dt - di) / dt * 100.0).clamp(0.0, 100.0)
        } else {
            0.0
        };
        self.prev_cpu_total = total;
        self.prev_cpu_idle = idle;
        self.has_prev_cpu = true;
        pct
    }

    fn read_meminfo(&mut self) -> (u64, u64, u64, u64) {
        let path = format!("{}/meminfo", self.proc_dir);
        if !self.read_file_buf(&path) {
            return (0, 0, 0, 0);
        }
        let (mut mem_total, mut mem_avail, mut mem_free, mut swap_total, mut swap_free) =
            (0u64, 0u64, 0u64, 0u64, 0u64);
        for line in self.buf.lines() {
            if let Some(v) = parse_kb(line, "MemTotal:") {
                mem_total = v;
            } else if let Some(v) = parse_kb(line, "MemAvailable:") {
                mem_avail = v;
            } else if let Some(v) = parse_kb(line, "MemFree:") {
                mem_free = v;
            } else if let Some(v) = parse_kb(line, "SwapTotal:") {
                swap_total = v;
            } else if let Some(v) = parse_kb(line, "SwapFree:") {
                swap_free = v;
            }
        }
        let avail = if mem_avail > 0 { mem_avail } else { mem_free };
        let mem_used = mem_total.saturating_sub(avail);
        let swap_used = swap_total.saturating_sub(swap_free);
        (mem_used, mem_total, swap_used, swap_total)
    }

    fn read_loadavg(&mut self) -> (f64, f64, f64) {
        let path = format!("{}/loadavg", self.proc_dir);
        if !self.read_file_buf(&path) {
            return (0.0, 0.0, 0.0);
        }
        let mut it = self.buf.split_whitespace();
        let l1 = it.next().and_then(|s| s.parse().ok()).unwrap_or(0.0);
        let l5 = it.next().and_then(|s| s.parse().ok()).unwrap_or(0.0);
        let l15 = it.next().and_then(|s| s.parse().ok()).unwrap_or(0.0);
        (l1, l5, l15)
    }

    fn read_uptime(&mut self) -> u64 {
        let path = format!("{}/uptime", self.proc_dir);
        if !self.read_file_buf(&path) {
            return 0;
        }
        self.buf
            .split_whitespace()
            .next()
            .and_then(|s| s.parse::<f64>().ok())
            .map(|v| v as u64)
            .unwrap_or(0)
    }

    fn read_net_dev(&mut self) -> (u64, u64) {
        let path = format!("{}/net/dev", self.proc_dir);
        if !self.read_file_buf(&path) {
            return (0, 0);
        }
        let (mut rx_tot, mut tx_tot) = (0u64, 0u64);
        for line in self.buf.lines().skip(2) {
            let Some((iface_raw, rest)) = line.split_once(':') else {
                continue;
            };
            let iface = iface_raw.trim().to_ascii_lowercase();
            if self
                .exclude_prefixes
                .iter()
                .any(|p| !p.is_empty() && (iface == *p || iface.starts_with(p)))
            {
                continue;
            }
            let mut cols = rest.split_whitespace();
            let rx: u64 = cols.next().and_then(|s| s.parse().ok()).unwrap_or(0);
            let tx: u64 = cols.nth(7).and_then(|s| s.parse().ok()).unwrap_or(0);
            rx_tot = rx_tot.saturating_add(rx);
            tx_tot = tx_tot.saturating_add(tx);
        }
        (rx_tot, tx_tot)
    }

    fn read_disk(&mut self, force: bool) -> (u64, u64) {
        if !force {
            if let Some(t) = self.last_disk_at {
                if t.elapsed() < Duration::from_secs(10) {
                    return (self.last_disk_used, self.last_disk_total);
                }
            }
        }
        let path = format!("{}/mounts", self.proc_dir);
        if !self.read_file_buf(&path) {
            return (0, 0);
        }
        let mut seen_dev = HashSet::new();
        let (mut used, mut total) = (0u64, 0u64);
        for line in self.buf.lines() {
            let mut cols = line.split_whitespace();
            let (Some(dev), Some(mnt), Some(fstype)) = (cols.next(), cols.next(), cols.next())
            else {
                continue;
            };
            if EXCLUDED_FS.contains(&fstype)
                || !dev.starts_with('/')
                || mnt.starts_with("/snap")
                || mnt.starts_with("/boot")
            {
                continue;
            }
            if !seen_dev.insert(dev.to_string()) {
                continue;
            }
            if let Some((u, t)) = statvfs_bytes(mnt) {
                used = used.saturating_add(u);
                total = total.saturating_add(t);
            }
        }
        // Fallback for container environments (Podman/Docker overlayfs) where no physical block mount matches
        if total == 0 {
            let root_path = std::env::var("HOST_ROOT").unwrap_or_else(|_| "/".to_string());
            if let Some((u, t)) = statvfs_bytes(&root_path) {
                used = u;
                total = t;
            }
        }
        self.last_disk_at = Some(Instant::now());
        self.last_disk_used = used;
        self.last_disk_total = total;
        (used, total)
    }

    fn read_cpu_info(&mut self) -> (String, u32) {
        let path = format!("{}/cpuinfo", self.proc_dir);
        if !self.read_file_buf(&path) {
            return (String::new(), 1);
        }
        let mut model = String::new();
        let mut cores = 0u32;
        for line in self.buf.lines() {
            if line.starts_with("processor") {
                cores += 1;
            } else if model.is_empty() && line.starts_with("model name") {
                if let Some((_, v)) = line.split_once(':') {
                    model = v.trim().to_string();
                }
            }
        }
        (model, cores.max(1))
    }

    fn read_os_release(&mut self) -> (String, String) {
        let syn = format!("{}/VERSION", self.etc_dir);
        if let Ok(s) = fs::read_to_string(&syn) {
            if s.contains("productversion") {
                return ("synology".to_string(), "Synology DSM".to_string());
            }
        }
        let owrt = format!("{}/openwrt_release", self.etc_dir);
        if let Ok(s) = fs::read_to_string(&owrt) {
            let mut desc = String::from("OpenWrt");
            for line in s.lines() {
                if let Some(v) = line.strip_prefix("DISTRIB_DESCRIPTION=") {
                    desc = v.trim_matches(|c| c == '"' || c == '\'').to_string();
                }
            }
            return ("openwrt".to_string(), desc);
        }
        let path = format!("{}/os-release", self.etc_dir);
        if !self.read_file_buf(&path) {
            return ("linux".to_string(), "Linux".to_string());
        }
        let (mut id, mut pretty) = (String::new(), String::new());
        for line in self.buf.lines() {
            if let Some(v) = line.strip_prefix("ID=") {
                id = v.trim_matches(|c| c == '"' || c == '\'').to_ascii_lowercase();
            } else if let Some(v) = line.strip_prefix("PRETTY_NAME=") {
                pretty = v.trim_matches(|c| c == '"' || c == '\'').to_string();
            }
        }
        let norm = if id.contains("openwrt") || id.contains("immortalwrt") || id.contains("lede") {
            "openwrt"
        } else if id.contains("ubuntu") {
            "ubuntu"
        } else if id.contains("debian") {
            "debian"
        } else if id.contains("alpine") {
            "alpine"
        } else if id.contains("rocky") {
            "rocky"
        } else if id.contains("alma") {
            "almalinux"
        } else if id.contains("centos") {
            "centos"
        } else if id.contains("fedora") {
            "fedora"
        } else if id.contains("arch") {
            "arch"
        } else if id.is_empty() {
            "linux"
        } else {
            &id
        };
        (norm.to_string(), pretty)
    }
}

fn parse_kb(line: &str, prefix: &str) -> Option<u64> {
    let rest = line.strip_prefix(prefix)?;
    let kb: u64 = rest.split_whitespace().next()?.parse().ok()?;
    Some(kb * 1024)
}

fn statvfs_bytes(mount: &str) -> Option<(u64, u64)> {
    let cpath = CString::new(mount).ok()?;
    unsafe {
        let mut st: libc::statvfs = std::mem::zeroed();
        if libc::statvfs(cpath.as_ptr(), &mut st) != 0 {
            return None;
        }
        let frsize = if st.f_frsize > 0 { st.f_frsize as u64 } else { st.f_bsize as u64 };
        let total = (st.f_blocks as u64).saturating_mul(frsize);
        let free = (st.f_bfree as u64).saturating_mul(frsize);
        if total == 0 {
            return None;
        }
        Some((total.saturating_sub(free), total))
    }
}

fn read_uname() -> (String, String) {
    unsafe {
        let mut u: libc::utsname = std::mem::zeroed();
        if libc::uname(&mut u) != 0 {
            return (String::new(), String::new());
        }
        let rel = CStr::from_ptr(u.release.as_ptr()).to_string_lossy().into_owned();
        let mach = CStr::from_ptr(u.machine.as_ptr()).to_string_lossy().into_owned();
        let arch = match mach.as_str() {
            "x86_64" => "amd64".to_string(),
            "aarch64" => "arm64".to_string(),
            _ => mach,
        };
        (rel, arch)
    }
}

fn detect_virt() -> String {
    if Path::new("/.dockerenv").exists() {
        return "docker".to_string();
    }
    if let Ok(s) = fs::read_to_string("/sys/class/dmi/id/product_name") {
        let low = s.to_ascii_lowercase();
        if low.contains("kvm") || low.contains("qemu") {
            return "kvm".to_string();
        }
        if low.contains("vmware") {
            return "vmware".to_string();
        }
        if low.contains("xen") {
            return "xen".to_string();
        }
    }
    "baremetal".to_string()
}

fn detect_ip_stack(host: &str, ipv6: bool) -> (bool, String) {
    let Ok(addrs) = (host, 80u16).to_socket_addrs() else {
        return (false, String::new());
    };
    let target: Option<SocketAddr> = addrs.into_iter().find(|a| a.is_ipv6() == ipv6);
    let Some(addr) = target else {
        return (false, String::new());
    };
    let Ok(mut stream) = TcpStream::connect_timeout(&addr, Duration::from_secs(4)) else {
        return (false, String::new());
    };
    let _ = stream.set_read_timeout(Some(Duration::from_secs(4)));
    let _ = stream.set_write_timeout(Some(Duration::from_secs(4)));
    let req = format!("GET / HTTP/1.1\r\nHost: {}\r\nConnection: close\r\n\r\n", host);
    if stream.write_all(req.as_bytes()).is_err() {
        return (true, String::new());
    }
    let mut resp = String::new();
    if stream.read_to_string(&mut resp).is_err() {
        return (true, String::new());
    }
    if let Some((_, body)) = resp.split_once("\r\n\r\n") {
        let ip = body.trim();
        if ip.parse::<std::net::IpAddr>().is_ok() {
            return (true, ip.to_string());
        }
    }
    (true, String::new())
}
