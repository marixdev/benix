package bench

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marixdev/benix/internal/report"
)

type speedServer struct {
	URL     string `json:"url"`
	Sponsor string `json:"sponsor"`
	Name    string `json:"name"`
	Country string `json:"country"`
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

var carrierNAT = netip.MustParsePrefix("100.64.0.0/10")

func publicDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if port != "443" && port != "8080" {
		return nil, fmt.Errorf("unsupported measurement port")
	}
	candidates, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 4 * time.Second}
	for _, addr := range candidates {
		addr = addr.Unmap()
		if !addr.IsGlobalUnicast() || addr.IsPrivate() || carrierNAT.Contains(addr) {
			continue
		}
		if conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.String(), port)); err == nil {
			return conn, nil
		}
	}
	return nil, fmt.Errorf("no reachable public endpoint")
}

func discover(ctx context.Context, client *http.Client, region string) *speedServer {
	endpoint := "https://www.speedtest.net/api/js/servers?engine=js&limit=5&search=" + url.QueryEscape(region)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var candidates []speedServer
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 128<<10)).Decode(&candidates) != nil {
		return nil
	}
	for _, candidate := range candidates {
		endpoint, err := url.Parse(candidate.URL)
		if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil ||
			endpoint.RawQuery != "" || endpoint.Fragment != "" || !strings.HasSuffix(endpoint.Path, "/upload.php") {
			continue
		}
		if p := endpoint.Port(); p != "" && p != "443" && p != "8080" {
			continue
		}
		return &candidate
	}
	return nil
}

func automaticNetwork(ctx context.Context, limit int64) []report.NetworkPoint {
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	transport := &http.Transport{DialContext: publicDial, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 5 * time.Second}
	defer transport.CloseIdleConnections()
	discovery := &http.Client{Transport: transport, Timeout: 7 * time.Second, CheckRedirect: noRedirect}
	client := &http.Client{Transport: transport, CheckRedirect: noRedirect}
	regions := []string{"Singapore", "Tokyo", "Frankfurt", "Los Angeles"}
	found := make([]*speedServer, len(regions))
	var work sync.WaitGroup
	for i, region := range regions {
		work.Add(1)
		go func() { defer work.Done(); found[i] = discover(ctx, discovery, region) }()
	}
	work.Wait()

	// Probe serially so points never contend for the same network capacity.
	// Report a Cloudflare edge measurement even when the regional directory
	// has no usable HTTPS endpoint.
	points := []report.NetworkPoint{
		probeNetworkPoint(ctx, client, "Cloudflare", "", "https://speed.cloudflare.com/__down?bytes="+strconv.FormatInt(limit, 10), "https://speed.cloudflare.com/__up", limit, false),
	}
	used := make(map[string]bool)
	for i, candidate := range found {
		if candidate == nil {
			points = append(points, report.NetworkPoint{
				Server: "Speedtest directory", Location: regions[i],
				Method: "HTTP", Error: "no usable HTTPS server returned for this region",
			})
			continue
		}
		if ctx.Err() != nil {
			continue
		}
		target, _ := url.Parse(candidate.URL)
		if used[target.Host] {
			continue
		}
		used[target.Host] = true
		download := *target
		download.Path = strings.TrimSuffix(download.Path, "upload.php") + "random4000x4000.jpg"
		download.RawPath = ""
		name := strings.TrimSpace(candidate.Sponsor)
		if name == "" {
			name = target.Hostname()
		}
		var location []string
		for _, field := range []string{candidate.Name, candidate.Country} {
			if field = strings.TrimSpace(field); field != "" {
				location = append(location, field)
			}
		}
		points = append(points, probeNetworkPoint(ctx, client, name, strings.Join(location, ", "), download.String(), target.String(), limit, true))
	}
	return points
}

func probeNetworkPoint(ctx context.Context, client *http.Client, name, location, download, upload string, limit int64, multipart bool) report.NetworkPoint {
	point := report.NetworkPoint{Server: name, Location: location, Method: "HTTP · time to response headers"}
	var failed []string
	for _, m := range networkWith(ctx, download, limit, client) {
		switch {
		case m.Error != "":
			failed = append(failed, "download: "+m.Error)
		case m.Unit == "ms":
			point.Latency = &m.Value
		case m.Unit == "B/s":
			point.Download = &m.Value
		}
	}
	m := networkUploadWith(ctx, upload, min(limit, 2*mib), client, multipart)
	if m.Error == "" {
		point.Upload = &m.Value
	} else {
		failed = append(failed, "upload: "+m.Error)
	}
	point.Error = strings.Join(failed, "; ")
	return point
}
