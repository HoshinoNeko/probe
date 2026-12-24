use std::fs::File;
use std::io::{self, BufRead, BufReader, Read, Write};
use std::net::{TcpStream, ToSocketAddrs};
use std::sync::Arc;
use std::time::Duration;

use rustls::client::danger::{HandshakeSignatureValid, ServerCertVerified, ServerCertVerifier};
use rustls::pki_types::{CertificateDer, ServerName, UnixTime};
use rustls::{ClientConfig, ClientConnection, DigitallySignedStruct, Error as TlsError, RootCertStore, SignatureScheme, StreamOwned};
use sha2::{Digest, Sha256};

enum Transport {
    Tls(Box<StreamOwned<ClientConnection, TcpStream>>),
    Plain(TcpStream),
}

impl Transport {
    fn set_read_timeout(&self, dur: Option<Duration>) -> io::Result<()> {
        match self {
            Transport::Tls(s) => s.sock.set_read_timeout(dur),
            Transport::Plain(s) => s.set_read_timeout(dur),
        }
    }
}

impl Read for Transport {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        match self {
            Transport::Tls(s) => s.read(buf),
            Transport::Plain(s) => s.read(buf),
        }
    }
}

impl Write for Transport {
    fn write(&mut self, buf: &[u8]) -> io::Result<usize> {
        match self {
            Transport::Tls(s) => s.write(buf),
            Transport::Plain(s) => s.write(buf),
        }
    }
    fn flush(&mut self) -> io::Result<()> {
        match self {
            Transport::Tls(s) => s.flush(),
            Transport::Plain(s) => s.flush(),
        }
    }
}

#[derive(Debug)]
struct FingerprintVerifier {
    expected_hex: String,
    algs: rustls::crypto::WebPkiSupportedAlgorithms,
}

impl ServerCertVerifier for FingerprintVerifier {
    fn verify_server_cert(
        &self,
        end_entity: &CertificateDer<'_>,
        _intermediates: &[CertificateDer<'_>],
        _server_name: &ServerName<'_>,
        _ocsp_response: &[u8],
        _now: UnixTime,
    ) -> Result<ServerCertVerified, TlsError> {
        let digest = Sha256::digest(end_entity.as_ref());
        let got = hex_encode(&digest);
        if constant_time_eq(got.as_bytes(), self.expected_hex.as_bytes()) {
            Ok(ServerCertVerified::assertion())
        } else {
            Err(TlsError::General(format!(
                "tls fingerprint mismatch: got {} want {}",
                got, self.expected_hex
            )))
        }
    }

    fn verify_tls12_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, TlsError> {
        rustls::crypto::verify_tls12_signature(message, cert, dss, &self.algs)
    }

    fn verify_tls13_signature(
        &self,
        message: &[u8],
        cert: &CertificateDer<'_>,
        dss: &DigitallySignedStruct,
    ) -> Result<HandshakeSignatureValid, TlsError> {
        rustls::crypto::verify_tls13_signature(message, cert, dss, &self.algs)
    }

    fn supported_verify_schemes(&self) -> Vec<SignatureScheme> {
        self.algs.supported_schemes()
    }
}

pub struct WsClient {
    reader: BufReader<Transport>,
    write_buf: Vec<u8>,
}

impl WsClient {
    pub fn connect(
        server_addr: &str,
        path: &str,
        fingerprint: Option<&str>,
        insecure: bool,
    ) -> io::Result<Self> {
        let (host, port) = split_host_port(server_addr);
        let addr_str = format!("{}:{}", host, port);
        let addrs: Vec<_> = addr_str.to_socket_addrs()?.collect();
        let mut last_err = io::Error::new(io::ErrorKind::Other, "no resolved addresses");
        let mut tcp = None;
        for a in addrs {
            match TcpStream::connect_timeout(&a, Duration::from_secs(10)) {
                Ok(s) => {
                    tcp = Some(s);
                    break;
                }
                Err(e) => last_err = e,
            }
        }
        let tcp = tcp.ok_or(last_err)?;
        tcp.set_nodelay(true).ok();
        tcp.set_read_timeout(Some(Duration::from_secs(15)))?;
        tcp.set_write_timeout(Some(Duration::from_secs(15)))?;

        let mut transport = if insecure {
            Transport::Plain(tcp)
        } else {
            let provider = Arc::new(rustls::crypto::ring::default_provider());
            let tls_cfg = if let Some(fp) = fingerprint.filter(|s| !s.is_empty()) {
                let verifier = Arc::new(FingerprintVerifier {
                    expected_hex: fp.to_ascii_lowercase(),
                    algs: provider.signature_verification_algorithms,
                });
                ClientConfig::builder_with_provider(provider)
                    .with_safe_default_protocol_versions()
                    .map_err(|e| io::Error::new(io::ErrorKind::Other, e.to_string()))?
                    .dangerous()
                    .with_custom_certificate_verifier(verifier)
                    .with_no_client_auth()
            } else {
                let mut roots = RootCertStore::empty();
                roots.extend(webpki_roots::TLS_SERVER_ROOTS.iter().cloned());
                ClientConfig::builder_with_provider(provider)
                    .with_safe_default_protocol_versions()
                    .map_err(|e| io::Error::new(io::ErrorKind::Other, e.to_string()))?
                    .with_root_certificates(roots)
                    .with_no_client_auth()
            };

            let sni = ServerName::try_from(host.to_string())
                .map_err(|_| io::Error::new(io::ErrorKind::InvalidInput, "invalid server name"))?;
            let conn = ClientConnection::new(Arc::new(tls_cfg), sni)
                .map_err(|e| io::Error::new(io::ErrorKind::Other, e.to_string()))?;
            Transport::Tls(Box::new(StreamOwned::new(conn, tcp)))
        };

        // RFC 6455 HTTP/1.1 Upgrade handshake
        let mut key_bytes = [0u8; 16];
        fill_random(&mut key_bytes)?;
        let ws_key = base64_encode(&key_bytes);

        let req = format!(
            "GET {} HTTP/1.1\r\n\
             Host: {}\r\n\
             Upgrade: websocket\r\n\
             Connection: Upgrade\r\n\
             Sec-WebSocket-Key: {}\r\n\
             Sec-WebSocket-Version: 13\r\n\
             User-Agent: probe-agent-rs/1.0\r\n\r\n",
            path, server_addr, ws_key
        );
        transport.write_all(req.as_bytes())?;
        transport.flush()?;

        let mut reader = BufReader::with_capacity(4096, transport);
        let mut status_line = String::new();
        reader.read_line(&mut status_line)?;
        if !status_line.contains(" 101 ") {
            return Err(io::Error::new(
                io::ErrorKind::Other,
                format!("ws handshake failed: {}", status_line.trim()),
            ));
        }
        let mut line = String::new();
        let mut header_count = 0usize;
        let mut has_upgrade_ws = false;
        loop {
            line.clear();
            let n = reader.read_line(&mut line)?;
            if n == 0 || line == "\r\n" || line == "\n" {
                break;
            }
            header_count += 1;
            if header_count > 64 || line.len() > 4096 {
                return Err(io::Error::new(io::ErrorKind::InvalidData, "ws response headers too large"));
            }
            if line.to_ascii_lowercase().starts_with("upgrade:") && line.to_ascii_lowercase().contains("websocket") {
                has_upgrade_ws = true;
            }
        }
        if !has_upgrade_ws {
            return Err(io::Error::new(io::ErrorKind::InvalidData, "missing Upgrade: websocket header"));
        }

        Ok(Self {
            reader,
            write_buf: Vec::with_capacity(1024),
        })
    }

    pub fn send_text(&mut self, text: &str) -> io::Result<()> {
        self.send_frame(0x81, text.as_bytes())
    }

    fn send_frame(&mut self, first_byte: u8, payload: &[u8]) -> io::Result<()> {
        self.write_buf.clear();
        self.write_buf.push(first_byte);

        let len = payload.len();
        if len < 126 {
            self.write_buf.push(0x80 | (len as u8));
        } else if len <= 65535 {
            self.write_buf.push(0x80 | 126);
            self.write_buf.extend_from_slice(&(len as u16).to_be_bytes());
        } else {
            self.write_buf.push(0x80 | 127);
            self.write_buf.extend_from_slice(&(len as u64).to_be_bytes());
        }

        let mut mask = [0u8; 4];
        fill_random(&mut mask)?;
        self.write_buf.extend_from_slice(&mask);

        for (i, &b) in payload.iter().enumerate() {
            self.write_buf.push(b ^ mask[i & 3]);
        }

        let tr = self.reader.get_mut();
        tr.write_all(&self.write_buf)?;
        tr.flush()
    }

    /// Reads next text message within `timeout`. Returns Ok(None) on timeout.
    pub fn recv_text(&mut self, timeout: Duration) -> io::Result<Option<String>> {
        loop {
            self.reader.get_ref().set_read_timeout(Some(timeout))?;
            let mut hdr = [0u8; 2];
            match self.reader.read(&mut hdr[..1]) {
                Ok(0) => return Err(io::Error::new(io::ErrorKind::UnexpectedEof, "ws closed")),
                Ok(1) => {}
                Ok(_) => unreachable!(),
                Err(e)
                    if e.kind() == io::ErrorKind::WouldBlock
                        || e.kind() == io::ErrorKind::TimedOut =>
                {
                    return Ok(None);
                }
                Err(e) => return Err(e),
            }

            // Once first byte arrived, use generous timeout to read complete frame
            self.reader
                .get_ref()
                .set_read_timeout(Some(Duration::from_secs(10)))?;
            self.reader.read_exact(&mut hdr[1..2])?;

            let opcode = hdr[0] & 0x0F;
            let masked = (hdr[1] & 0x80) != 0;
            let mut len = (hdr[1] & 0x7F) as u64;
            if len == 126 {
                let mut ext = [0u8; 2];
                self.reader.read_exact(&mut ext)?;
                len = u16::from_be_bytes(ext) as u64;
            } else if len == 127 {
                let mut ext = [0u8; 8];
                self.reader.read_exact(&mut ext)?;
                len = u64::from_be_bytes(ext);
            }
            if len > 256 * 1024 {
                return Err(io::Error::new(io::ErrorKind::InvalidData, "frame too large"));
            }

            let mut mask = [0u8; 4];
            if masked {
                self.reader.read_exact(&mut mask)?;
            }
            let mut data = vec![0u8; len as usize];
            if len > 0 {
                self.reader.read_exact(&mut data)?;
                if masked {
                    for (i, b) in data.iter_mut().enumerate() {
                        *b ^= mask[i & 3];
                    }
                }
            }

            match opcode {
                0x1 => {
                    let s = String::from_utf8(data)
                        .map_err(|e| io::Error::new(io::ErrorKind::InvalidData, e))?;
                    return Ok(Some(s));
                }
                0x8 => {
                    return Err(io::Error::new(io::ErrorKind::ConnectionReset, "server closed ws"));
                }
                0x9 => {
                    // Ping -> reply Pong
                    self.send_frame(0x8A, &data)?;
                }
                0xA => {
                    // Pong -> ignore
                }
                _ => {}
            }
        }
    }
}

fn split_host_port(addr: &str) -> (&str, u16) {
    if let Some(rest) = addr.strip_prefix('[') {
        if let Some((h, p)) = rest.split_once("]:") {
            return (h, p.parse().unwrap_or(443));
        }
    }
    if let Some((h, p)) = addr.rsplit_once(':') {
        if !h.contains(':') {
            return (h, p.parse().unwrap_or(443));
        }
    }
    (addr, 443)
}

fn fill_random(buf: &mut [u8]) -> io::Result<()> {
    let mut f = File::open("/dev/urandom")?;
    f.read_exact(buf)
}

pub fn hex_encode(bytes: &[u8]) -> String {
    const HEX: &[u8; 16] = b"0123456789abcdef";
    let mut out = String::with_capacity(bytes.len() * 2);
    for &b in bytes {
        out.push(HEX[(b >> 4) as usize] as char);
        out.push(HEX[(b & 0x0F) as usize] as char);
    }
    out
}

fn constant_time_eq(a: &[u8], b: &[u8]) -> bool {
    if a.len() != b.len() {
        return false;
    }
    let mut diff = 0u8;
    for (&x, &y) in a.iter().zip(b.iter()) {
        diff |= x ^ y;
    }
    diff == 0
}

fn base64_encode(input: &[u8]) -> String {
    const TBL: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::with_capacity(((input.len() + 2) / 3) * 4);
    for chunk in input.chunks(3) {
        let b0 = chunk[0] as u32;
        let b1 = if chunk.len() > 1 { chunk[1] as u32 } else { 0 };
        let b2 = if chunk.len() > 2 { chunk[2] as u32 } else { 0 };
        let n = (b0 << 16) | (b1 << 8) | b2;
        out.push(TBL[((n >> 18) & 63) as usize] as char);
        out.push(TBL[((n >> 12) & 63) as usize] as char);
        out.push(if chunk.len() > 1 { TBL[((n >> 6) & 63) as usize] as char } else { '=' });
        out.push(if chunk.len() > 2 { TBL[(n & 63) as usize] as char } else { '=' });
    }
    out
}
