package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/marixdev/benix/internal/bench"
	"github.com/marixdev/benix/internal/report"
)

var version = "2.0.0-dev"
var defaultAPI = "https://benix.app"

type endpoints []string

func (e *endpoints) String() string     { return strings.Join(*e, ", ") }
func (e *endpoints) Set(v string) error { *e = append(*e, v); return nil }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out, errOut io.Writer) error {
	flags := flag.NewFlagSet("benix", flag.ContinueOnError)
	flags.SetOutput(errOut)
	profile := flags.String("profile", "quick", "quick or full")
	only := flags.String("only", "", "run only cpu, memory, disk or network")
	dir := flags.String("disk-dir", ".", "directory for the temporary disk test file")
	fio := flags.Bool("fio", false, "run detailed direct-I/O disk benchmarks using installed fio")
	outFile := flags.String("output", "", "save JSON to a new file")
	format := flags.Bool("json", false, "write JSON to stdout")
	showVersion := flags.Bool("version", false, "print version")
	api := flags.String("api", defaultAPI, "report API base URL")
	autoNetwork := flags.Bool("network-auto", false, "discover and test public network endpoints")
	provider := flags.String("provider", "", "provider label to include in the report")
	location := flags.String("location", "", "server location label to include in the report")
	budget := flags.Int64("network-mib", 8, "maximum download MiB per endpoint (1–128)")
	var upload, unlisted, quiet bool
	flags.BoolVar(&upload, "upload", false, "submit a public report")
	flags.BoolVar(&upload, "u", false, "alias for --upload")
	flags.BoolVar(&unlisted, "private", false, "omit report from public listings (requires --upload)")
	flags.BoolVar(&unlisted, "p", false, "alias for --private")
	flags.BoolVar(&quiet, "quiet", false, "suppress terminal summary")
	flags.BoolVar(&quiet, "q", false, "alias for --quiet")
	var targets, uploadTargets, iperfTargets endpoints
	flags.Var(&iperfTargets, "iperf3", "TCP benchmark to an authorized iperf3 host:port (repeatable)")
	flags.Var(&targets, "network", "HTTPS download URL (repeatable)")
	flags.Var(&uploadTargets, "network-upload", "HTTPS endpoint accepting a raw POST body (repeatable)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *showVersion {
		fmt.Fprintln(out, version)
		return nil
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if *profile != "quick" && *profile != "full" {
		return errors.New("profile must be quick or full")
	}
	switch *only {
	case "", "cpu", "memory", "disk", "network":
	default:
		return errors.New("invalid --only value")
	}
	if *budget < 1 || *budget > 128 || len(targets)+len(uploadTargets) > 20 {
		return errors.New("set 1–128 MiB and at most 20 network endpoints")
	}
	if *only == "network" && !*autoNetwork && len(targets)+len(uploadTargets)+len(iperfTargets) == 0 {
		return errors.New("network benchmark requires --network-auto or at least one network endpoint")
	}
	var iperfBinary string
	if len(iperfTargets) > 0 {
		if len(iperfTargets) > 15 || (*only != "" && *only != "network") {
			return errors.New("use at most 15 iperf3 endpoints with a network benchmark")
		}
		for _, target := range iperfTargets {
			if _, _, err := bench.ParseIperfTarget(target); err != nil {
				return err
			}
		}
		var err error
		iperfBinary, err = exec.LookPath("iperf3")
		if err != nil {
			return errors.New("--iperf3 requires iperf3 in PATH")
		}
	}
	if unlisted && !upload {
		return errors.New("--private requires --upload")
	}
	if len(*provider) > 120 || len(*location) > 120 {
		return errors.New("provider and location labels must be at most 120 bytes")
	}
	r := bench.Run(ctx, version, bench.Options{NetworkAuto: *autoNetwork, IperfBinary: iperfBinary, IperfTargets: iperfTargets, Profile: *profile, Directory: *dir, Network: targets, Upload: uploadTargets, UseFio: *fio, Only: *only, NetworkBytes: *budget * 1024 * 1024})
	r.System.Provider, r.System.Location = strings.TrimSpace(*provider), strings.TrimSpace(*location)
	if err := ctx.Err(); err != nil {
		return err
	}
	if *outFile != "" {
		f, err := os.OpenFile(*outFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		writeErr := json.NewEncoder(f).Encode(r)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			os.Remove(*outFile)
			return err
		}
	}
	if *format {
		if err := json.NewEncoder(out).Encode(r); err != nil {
			return err
		}
	} else if !quiet {
		fmt.Fprintf(out, "Benix %s · %s\n%s · %s · %d workers\n", version, r.Profile, r.System.OS, r.System.Arch, r.System.Workers)
		for _, point := range r.Network {
			fmt.Fprintf(out, "%-8s %s %s · download %s · upload %s · latency %s", "network", point.Server, point.Location, rateText(point.Download), rateText(point.Upload), latencyText(point.Latency))
			if point.Method != "" {
				fmt.Fprintf(out, " · %s", point.Method)
			}
			if point.Error != "" {
				fmt.Fprintf(out, " · %s", point.Error)
			}
			fmt.Fprintln(out)
		}
		for _, m := range r.Metrics {
			if m.Error != "" {
				fmt.Fprintf(out, "%-8s %-26s  %s\n", m.Group, m.Name, m.Error)
				continue
			}
			fmt.Fprintf(out, "%-8s %-26s  %.2f %s  (%s)\n", m.Group, m.Name, m.Value, m.Unit, m.Method)
		}
	}
	if upload {
		link, err := submit(ctx, *api, r, unlisted)
		if err != nil {
			return err
		}
		fmt.Fprintln(errOut, link)
	}
	return nil
}

func rateText(rate *float64) string {
	if rate == nil {
		return "—"
	}
	return fmt.Sprintf("%.2f Mbps", *rate*8/1e6)
}

func latencyText(ms *float64) string {
	if ms == nil {
		return "—"
	}
	return fmt.Sprintf("%.2f ms", *ms)
}

func submit(ctx context.Context, base string, r report.Report, unlisted bool) (string, error) {
	u, err := url.Parse(base)
	if err != nil || u.User != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return "", errors.New("API base URL must use HTTPS or local loopback")
	}
	data, err := json.Marshal(struct {
		Report   report.Report `json:"report"`
		Unlisted bool          `json:"unlisted"`
	}{r, unlisted})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/api/v2/reports", bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("report upload failed: HTTP %d", res.StatusCode)
	}
	var result struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&result); err != nil {
		return "", err
	}
	if result.URL == "" {
		return "", errors.New("missing report URL")
	}
	return result.URL, nil
}
