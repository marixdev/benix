package bench

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/marixdev/benix/internal/report"
)

// ParseIperfTarget requires an explicit host and port for a TCP benchmark.
func ParseIperfTarget(target string) (host, port string, err error) {
	host, port, err = net.SplitHostPort(target)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || number == 0 || host == "" || strings.HasPrefix(host, "-") ||
		strings.ContainsAny(host, " /\\\t\r\n") || len(target) > 160 {
		return "", "", errors.New("iperf3 target must be host:port (use [address]:port for IPv6)")
	}
	return host, port, nil
}

func iperfPoint(ctx context.Context, binary, target string) report.NetworkPoint {
	point := report.NetworkPoint{Server: target, Method: "iperf3 TCP · 8 streams · 10 s per direction"}
	host, port, err := ParseIperfTarget(target)
	if err != nil {
		point.Error = err.Error()
		return point
	}
	args := []string{"--client", host, "--port", port, "--json", "--parallel", "8", "--time", "10"}
	var failures []string
	point.Upload, err = iperfRate(ctx, binary, args)
	if err != nil {
		failures = append(failures, "upload: "+err.Error())
	}
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
		point.Download, err = iperfRate(ctx, binary, append(args, "--reverse"))
		if err != nil {
			failures = append(failures, "download: "+err.Error())
		}
	}
	point.Error = strings.Join(failures, "; ")
	return point
}

func iperfRate(ctx context.Context, binary string, args []string) (*float64, error) {
	runCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	data, err := exec.CommandContext(runCtx, binary, args...).Output()
	if runCtx.Err() != nil {
		return nil, runCtx.Err()
	}
	var result struct {
		Error string `json:"error"`
		End   struct {
			Received struct {
				BitsPerSecond float64 `json:"bits_per_second"`
			} `json:"sum_received"`
		} `json:"end"`
	}
	decodeErr := json.Unmarshal(data, &result)
	if decodeErr == nil && result.Error != "" {
		message := strings.Join(strings.Fields(result.Error), " ")
		if len(message) > 100 {
			message = strings.ToValidUTF8(message[:100], "")
		}
		if !utf8.ValidString(message) || message == "" {
			return nil, errors.New("iperf3 reported a test failure")
		}
		return nil, errors.New(message)
	}
	if err != nil {
		return nil, err
	}
	if decodeErr != nil || result.End.Received.BitsPerSecond <= 0 || math.IsInf(result.End.Received.BitsPerSecond, 0) {
		return nil, errors.New("iperf3 returned no receiver throughput")
	}
	// Schema 2 stores bytes per second, including fields named *_bps.
	rate := result.End.Received.BitsPerSecond / 8
	return &rate, nil
}
