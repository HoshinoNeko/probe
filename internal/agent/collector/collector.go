package collector

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	probev1 "github.com/hoshinoneko/probe/gen/probe/v1"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	gnet "github.com/shirou/gopsutil/v4/net"
)

var excludedFSTypes = map[string]bool{
	"tmpfs": true, "devtmpfs": true, "overlay": true, "squashfs": true,
	"proc": true, "sysfs": true, "cgroup": true, "cgroup2": true,
	"devpts": true, "mqueue": true, "hugetlbfs": true, "debugfs": true,
	"tracefs": true, "fusectl": true, "pstore": true, "autofs": true,
	"securityfs": true, "configfs": true, "ramfs": true, "nsfs": true,
	"efivarfs": true, "bpf": true, "selinuxfs": true,
}

type Collector struct {
	mu              sync.RWMutex
	excludePrefixes []string

	lastNetAt   time.Time
	lastRxBytes uint64
	lastTxBytes uint64

	lastDiskAt    time.Time
	lastDiskUsed  uint64
	lastDiskTotal uint64

	bootID string
}

func New() *Collector {
	c := &Collector{
		excludePrefixes: []string{
			"lo", "docker", "veth", "br-", "virbr", "tun", "tap", "wg", "tailscale", "flannel", "cni", "kube",
		},
		bootID: readBootID(),
	}
	// Prime CPU diff measurement
	_, _ = cpu.Percent(0, false)
	return c
}

func (c *Collector) SetNetExcludePrefixes(prefixes []string) {
	if len(prefixes) == 0 {
		return
	}
	c.mu.Lock()
	c.excludePrefixes = append([]string(nil), prefixes...)
	c.mu.Unlock()
}

func (c *Collector) CollectStatic(ctx context.Context) *probev1.StaticInfo {
	osID, osName := readOSRelease()
	hInfo, _ := host.InfoWithContext(ctx)
	kernel := ""
	virt := ""
	if hInfo != nil {
		kernel = hInfo.KernelVersion
		virt = hInfo.VirtualizationSystem
		if osID == "" {
			osID = strings.ToLower(hInfo.Platform)
		}
		if osName == "" {
			osName = hInfo.Platform + " " + hInfo.PlatformVersion
		}
	}
	if virt == "" {
		virt = "baremetal"
	}

	cpuModel := ""
	cores, _ := cpu.CountsWithContext(ctx, true)
	if infos, err := cpu.InfoWithContext(ctx); err == nil && len(infos) > 0 {
		cpuModel = infos[0].ModelName
		if cores <= 0 {
			cores = int(infos[0].Cores)
		}
	}
	if cores <= 0 {
		cores = runtime.NumCPU()
	}

	var memTotal uint64
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil && vm != nil {
		memTotal = vm.Total
	}
	_, diskTotal := c.collectDisk(ctx, true)

	hasV4, ipv4 := detectIPStack(ctx, "tcp4", "https://api4.ipify.org")
	hasV6, ipv6 := detectIPStack(ctx, "tcp6", "https://api6.ipify.org")

	return &probev1.StaticInfo{
		OsId:      normalizeOSID(osID),
		OsName:    strings.TrimSpace(osName),
		Kernel:    kernel,
		Arch:      runtime.GOARCH,
		Virt:      virt,
		CpuModel:  cpuModel,
		CpuCores:  uint32(cores),
		MemTotal:  memTotal,
		DiskTotal: diskTotal,
		HasIpv4:   hasV4,
		HasIpv6:   hasV6,
		Ipv4:      ipv4,
		Ipv6:      ipv6,
		BootId:    c.bootID,
	}
}

func (c *Collector) CollectMetric(ctx context.Context) *probev1.MetricReport {
	now := time.Now()
	rep := &probev1.MetricReport{
		TimestampMs: now.UnixMilli(),
		BootId:      c.bootID,
	}

	if pcts, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(pcts) > 0 {
		rep.CpuUsage = pcts[0]
	}

	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil && vm != nil {
		rep.MemTotal = vm.Total
		if vm.Available > 0 && vm.Total >= vm.Available {
			rep.MemUsed = vm.Total - vm.Available
		} else {
			rep.MemUsed = vm.Used
		}
	}
	if sw, err := mem.SwapMemoryWithContext(ctx); err == nil && sw != nil {
		rep.SwapUsed = sw.Used
		rep.SwapTotal = sw.Total
	}

	rep.DiskUsed, rep.DiskTotal = c.collectDisk(ctx, false)

	if avg, err := load.AvgWithContext(ctx); err == nil && avg != nil {
		rep.Load1 = avg.Load1
		rep.Load5 = avg.Load5
		rep.Load15 = avg.Load15
	}

	if up, err := host.UptimeWithContext(ctx); err == nil {
		rep.UptimeSec = up
	}

	rxTotal, txTotal := c.collectNetCounters(ctx)
	rep.NetRxBytesTotal = rxTotal
	rep.NetTxBytesTotal = txTotal

	c.mu.Lock()
	if !c.lastNetAt.IsZero() {
		dt := now.Sub(c.lastNetAt).Seconds()
		if dt > 0.1 {
			if rxTotal >= c.lastRxBytes {
				rep.NetRxBps = uint64(float64(rxTotal-c.lastRxBytes) / dt)
			}
			if txTotal >= c.lastTxBytes {
				rep.NetTxBps = uint64(float64(txTotal-c.lastTxBytes) / dt)
			}
		}
	}
	c.lastNetAt = now
	c.lastRxBytes = rxTotal
	c.lastTxBytes = txTotal
	c.mu.Unlock()

	return rep
}

func (c *Collector) collectDisk(ctx context.Context, force bool) (used, total uint64) {
	c.mu.RLock()
	if !force && !c.lastDiskAt.IsZero() && time.Since(c.lastDiskAt) < 10*time.Second {
		u, t := c.lastDiskUsed, c.lastDiskTotal
		c.mu.RUnlock()
		return u, t
	}
	c.mu.RUnlock()

	parts, err := disk.PartitionsWithContext(ctx, false)
	if err != nil {
		return 0, 0
	}
	seenDev := make(map[string]bool)
	for _, p := range parts {
		fs := strings.ToLower(p.Fstype)
		if excludedFSTypes[fs] || strings.HasPrefix(p.Mountpoint, "/snap") || strings.HasPrefix(p.Mountpoint, "/boot") {
			continue
		}
		if p.Device != "" && seenDev[p.Device] {
			continue
		}
		u, err := disk.UsageWithContext(ctx, p.Mountpoint)
		if err != nil || u == nil || u.Total == 0 {
			continue
		}
		if p.Device != "" {
			seenDev[p.Device] = true
		}
		used += u.Used
		total += u.Total
	}

	// Fallback for container environments (Podman/Docker overlayfs) where no physical block mount matches
	if total == 0 {
		rootPath := os.Getenv("HOST_ROOT")
		if rootPath == "" {
			rootPath = "/"
		}
		if u, err := disk.UsageWithContext(ctx, rootPath); err == nil && u != nil && u.Total > 0 {
			used = u.Used
			total = u.Total
		}
	}

	c.mu.Lock()
	c.lastDiskAt = time.Now()
	c.lastDiskUsed = used
	c.lastDiskTotal = total
	c.mu.Unlock()
	return used, total
}

func (c *Collector) collectNetCounters(ctx context.Context) (rxTotal, txTotal uint64) {
	stats, err := gnet.IOCountersWithContext(ctx, true)
	if err != nil {
		return 0, 0
	}
	c.mu.RLock()
	excludes := c.excludePrefixes
	c.mu.RUnlock()

	for _, st := range stats {
		if isExcludedNIC(st.Name, excludes) {
			continue
		}
		rxTotal += st.BytesRecv
		txTotal += st.BytesSent
	}
	return rxTotal, txTotal
}

func isExcludedNIC(name string, prefixes []string) bool {
	low := strings.ToLower(name)
	for _, p := range prefixes {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if low == p || strings.HasPrefix(low, p) {
			return true
		}
	}
	return false
}

func readBootID() string {
	procDir := os.Getenv("HOST_PROC")
	if procDir == "" {
		procDir = "/proc"
	}
	b, err := os.ReadFile(filepath.Join(procDir, "sys/kernel/random/boot_id"))
	if err == nil {
		return strings.TrimSpace(string(b))
	}
	if bt, err := host.BootTime(); err == nil && bt > 0 {
		return time.Unix(int64(bt), 0).UTC().Format(time.RFC3339)
	}
	return ""
}

func readOSRelease() (id, pretty string) {
	etcDir := os.Getenv("HOST_ETC")
	if etcDir == "" {
		etcDir = "/etc"
	}
	// Check Synology DSM
	if _, err := os.Stat(filepath.Join(etcDir, "VERSION")); err == nil {
		if data, err := os.ReadFile(filepath.Join(etcDir, "VERSION")); err == nil && strings.Contains(string(data), "productversion") {
			return "synology", "Synology DSM"
		}
	}
	// Check OpenWrt / ImmortalWrt / LEDE
	if data, err := os.ReadFile(filepath.Join(etcDir, "openwrt_release")); err == nil {
		desc := "OpenWrt"
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "DISTRIB_DESCRIPTION=") {
				desc = strings.Trim(strings.TrimPrefix(line, "DISTRIB_DESCRIPTION="), `"'`)
			}
		}
		return "openwrt", desc
	}
	f, err := os.Open(filepath.Join(etcDir, "os-release"))
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "ID=") {
			id = strings.Trim(strings.TrimPrefix(line, "ID="), `"'`)
		} else if strings.HasPrefix(line, "PRETTY_NAME=") {
			pretty = strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"'`)
		}
	}
	return id, pretty
}

func normalizeOSID(id string) string {
	low := strings.ToLower(strings.TrimSpace(id))
	switch {
	case strings.Contains(low, "openwrt"), strings.Contains(low, "immortalwrt"), strings.Contains(low, "lede"):
		return "openwrt"
	case strings.Contains(low, "ubuntu"):
		return "ubuntu"
	case strings.Contains(low, "debian"):
		return "debian"
	case strings.Contains(low, "alpine"):
		return "alpine"
	case strings.Contains(low, "rocky"):
		return "rocky"
	case strings.Contains(low, "alma"):
		return "almalinux"
	case strings.Contains(low, "centos"):
		return "centos"
	case strings.Contains(low, "fedora"):
		return "fedora"
	case strings.Contains(low, "arch"):
		return "arch"
	case strings.Contains(low, "synology"), strings.Contains(low, "dsm"):
		return "synology"
	default:
		if low == "" {
			return "linux"
		}
		return low
	}
}

func detectIPStack(ctx context.Context, network, urlStr string) (bool, string) {
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: func(c context.Context, _, addr string) (net.Conn, error) {
				return dialer.DialContext(c, network, addr)
			},
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return false, ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	if err != nil {
		return false, ""
	}
	ip := strings.TrimSpace(string(body))
	if net.ParseIP(ip) == nil {
		return false, ""
	}
	return true, ip
}
