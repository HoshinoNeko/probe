package ping

import (
	"context"
	"fmt"
	"math"
	"net"
	"strings"
	"sync"
	"time"

	probev1 "github.com/hoshinoneko/probe/gen/probe/v1"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
)

// RunBatch probes all configured targets concurrently and returns a PingBatch.
func RunBatch(ctx context.Context, targets []*probev1.PingTargetSpec, count int) *probev1.PingBatch {
	if count <= 0 {
		count = 10
	}
	results := make([]*probev1.PingResult, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(idx int, spec *probev1.PingTargetSpec) {
			defer wg.Done()
			results[idx] = probeTarget(ctx, spec, count)
		}(i, t)
	}
	wg.Wait()

	return &probev1.PingBatch{
		TimestampMs: time.Now().UnixMilli(),
		Results:     results,
	}
}

func probeTarget(ctx context.Context, spec *probev1.PingTargetSpec, count int) *probev1.PingResult {
	res := &probev1.PingResult{
		TargetId:   spec.Id,
		Isp:        spec.Isp,
		TargetName: spec.Name,
	}
	method := strings.ToLower(strings.TrimSpace(spec.Method))
	var rtts []float64
	for i := 0; i < count; i++ {
		if ctx.Err() != nil {
			break
		}
		var d time.Duration
		var err error
		if method == "icmp" {
			d, err = icmpPingOnce(ctx, spec.Host, i+1)
			if err != nil {
				// Fallback to TCP ping if CAP_NET_RAW is unavailable
				d, err = tcpPingOnce(ctx, spec.Host, int(spec.Port))
			}
		} else {
			d, err = tcpPingOnce(ctx, spec.Host, int(spec.Port))
		}
		if err == nil {
			rtts = append(rtts, float64(d.Microseconds())/1000.0)
		}
		select {
		case <-ctx.Done():
			break
		case <-time.After(150 * time.Millisecond):
		}
	}

	if len(rtts) == 0 {
		res.Timeout = true
		res.LossPct = 100
		return res
	}

	minMS, maxMS, sumMS := rtts[0], rtts[0], 0.0
	for _, v := range rtts {
		sumMS += v
		if v < minMS {
			minMS = v
		}
		if v > maxMS {
			maxMS = v
		}
	}
	res.AvgMs = round1(sumMS / float64(len(rtts)))
	res.MinMs = round1(minMS)
	res.MaxMs = round1(maxMS)
	res.LossPct = round1(float64(count-len(rtts)) / float64(count) * 100.0)
	return res
}

func tcpPingOnce(ctx context.Context, host string, port int) (time.Duration, error) {
	if port <= 0 {
		port = 443
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	dialer := net.Dialer{Timeout: 2500 * time.Millisecond}
	start := time.Now()
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return 0, err
	}
	elapsed := time.Since(start)
	_ = conn.Close()
	return elapsed, nil
}

func icmpPingOnce(ctx context.Context, host string, seq int) (time.Duration, error) {
	ipAddr, err := net.ResolveIPAddr("ip4", host)
	if err != nil {
		return 0, err
	}
	c, err := icmp.ListenPacket("ip4:icmp", "0.0.0.0")
	if err != nil {
		return 0, err
	}
	defer c.Close()

	msg := icmp.Message{
		Type: ipv4.ICMPTypeEcho,
		Code: 0,
		Body: &icmp.Echo{
			ID:   0x5052,
			Seq:  seq,
			Data: []byte("probe"),
		},
	}
	wb, err := msg.Marshal(nil)
	if err != nil {
		return 0, err
	}
	_ = c.SetDeadline(time.Now().Add(2500 * time.Millisecond))
	start := time.Now()
	if _, err := c.WriteTo(wb, ipAddr); err != nil {
		return 0, err
	}
	rb := make([]byte, 1500)
	n, _, err := c.ReadFrom(rb)
	if err != nil {
		return 0, err
	}
	elapsed := time.Since(start)
	rm, err := icmp.ParseMessage(1, rb[:n])
	if err != nil || rm.Type != ipv4.ICMPTypeEchoReply {
		return 0, fmt.Errorf("unexpected icmp reply")
	}
	return elapsed, nil
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
