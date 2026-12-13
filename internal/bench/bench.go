package bench

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marixdev/benix/internal/report"
)

const mib = 1024 * 1024

type Options struct {
	Profile, Directory string
	Network            []string
	NetworkAuto        bool
	IperfTargets       []string
	IperfBinary        string
	UseFio             bool
	Only               string
	NetworkBytes       int64
	Upload             []string
}

func read(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func info(directory string) report.System {
	s := report.System{OS: runtime.GOOS, Arch: runtime.GOARCH, Kernel: read("/proc/sys/kernel/osrelease"), CPUs: runtime.NumCPU(), Workers: runtime.GOMAXPROCS(0)}
	for line := range strings.Lines(read("/etc/os-release")) {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			s.OS = strings.Trim(v, "\"")
		}
	}
	for line := range strings.Lines(read("/proc/meminfo")) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			s.Memory = n * 1024
		case "MemAvailable:":
			s.Available = n * 1024
		case "SwapTotal:":
			s.SwapTotal = n * 1024
		case "SwapFree:":
			free := n * 1024
			s.SwapFree = &free
		}
	}
	for line := range strings.Lines(read("/proc/cpuinfo")) {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "model name", "Hardware":
			if s.CPUModel == "" {
				s.CPUModel = strings.TrimSpace(value)
			}
		case "cpu MHz":
			if s.Frequency == 0 {
				s.Frequency, _ = strconv.ParseFloat(strings.TrimSpace(value), 64)
			}
		}
	}
	if fields := strings.Fields(read("/proc/uptime")); len(fields) > 0 {
		seconds, _ := strconv.ParseFloat(fields[0], 64)
		if seconds > 0 {
			s.Uptime = uint64(seconds)
		}
	}
	if fields := strings.Fields(read("/proc/loadavg")); len(fields) >= 3 {
		s.LoadAverage = strings.Join(fields[:3], ", ")
	}
	if p, err := exec.LookPath("df"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if b, err := exec.CommandContext(ctx, p, "-Pk", "--", directory).Output(); err == nil {
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			if fields := strings.Fields(lines[len(lines)-1]); len(fields) >= 6 {
				total, totalErr := strconv.ParseUint(fields[1], 10, 64)
				free, freeErr := strconv.ParseUint(fields[3], 10, 64)
				if totalErr == nil && freeErr == nil {
					s.DiskTotal = total * 1024
					available := free * 1024
					s.DiskAvailable = &available
				}
			}
		}
		cancel()
	}
	if p, err := exec.LookPath("systemd-detect-virt"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if b, err := exec.CommandContext(ctx, p).Output(); err == nil {
			s.Virtualization = strings.TrimSpace(string(b))
		}
	}
	return s
}

func cgroupAvailable(available uint64) uint64 {
	for line := range strings.Lines(read("/proc/self/cgroup")) {
		group, ok := strings.CutPrefix(strings.TrimSpace(line), "0::")
		if !ok {
			continue
		}
		root := "/sys/fs/cgroup"
		dir := filepath.Join(root, filepath.Clean("/"+group))
		for {
			max, e1 := strconv.ParseUint(read(filepath.Join(dir, "memory.max")), 10, 64)
			current, e2 := strconv.ParseUint(read(filepath.Join(dir, "memory.current")), 10, 64)
			if e1 == nil && e2 == nil {
				left := max - min(max, current)
				available = min(available, left)
			}
			if dir == root {
				break
			}
			dir = filepath.Dir(dir)
		}
	}
	return available
}

func Run(ctx context.Context, version string, o Options) report.Report {
	r := report.Report{Schema: report.Schema, Version: version, Profile: o.Profile, At: time.Now().UTC(), System: info(o.Directory), Metrics: []report.Metric{}}
	duration := 350 * time.Millisecond
	budget := int64(16 * mib)
	if o.Profile == "full" {
		duration = 2 * time.Second
		budget = 128 * mib
	}
	if o.Only == "" || o.Only == "cpu" {
		r.Metrics = append(r.Metrics, cpu(ctx, r.System.Workers, duration)...)
	}
	if ctx.Err() == nil && (o.Only == "" || o.Only == "memory") {
		r.Metrics = append(r.Metrics, memory(ctx, r.System.Available, budget)...)
	}
	if ctx.Err() == nil && (o.Only == "" || o.Only == "disk") {
		r.Metrics = append(r.Metrics, disk(ctx, o.Directory, budget, o.UseFio)...)
	}
	if o.Only == "" || o.Only == "network" {
		for _, target := range o.IperfTargets {
			if ctx.Err() != nil {
				break
			}
			r.Network = append(r.Network, iperfPoint(ctx, o.IperfBinary, target))
		}
		if o.NetworkAuto && ctx.Err() == nil {
			points := automaticNetwork(ctx, o.NetworkBytes)
			r.Network = append(r.Network, points...)
			for _, point := range points {
				if point.Error == "" {
					continue
				}
				r.Metrics = append(r.Metrics, failure("network", "Automatic network test", errors.New(point.Error)))
				break
			}
		}
		for _, target := range o.Network {
			if ctx.Err() != nil {
				break
			}
			r.Metrics = append(r.Metrics, network(ctx, target, o.NetworkBytes)...)
		}
		for _, target := range o.Upload {
			if ctx.Err() != nil {
				break
			}
			r.Metrics = append(r.Metrics, networkUpload(ctx, target, o.NetworkBytes))
		}
	}
	return r
}

func measurement(group, name, unit, method string, value float64) report.Metric {
	return report.Metric{Group: group, Name: name, Value: value, Unit: unit, Method: method}
}
func failure(group, name string, err error) report.Metric {
	var fileError *os.PathError
	if errors.As(err, &fileError) {
		err = fileError.Err
	}
	return report.Metric{Group: group, Name: name, Error: err.Error()}
}

func cpu(ctx context.Context, workers int, duration time.Duration) []report.Metric {
	work := func(threads int, run func([]byte)) float64 {
		count := make([]uint64, threads)
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(threads)
		var runCtx context.Context
		for i := range count {
			go func() {
				defer wg.Done()
				block := make([]byte, 32*1024)
				<-start
				for runCtx.Err() == nil {
					run(block)
					count[i] += uint64(len(block))
				}
			}()
		}
		begin := time.Now()
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, duration)
		defer cancel()
		close(start)
		wg.Wait()
		var total uint64
		for _, i := range count {
			total += i
		}
		return float64(total) / time.Since(begin).Seconds()
	}
	hash := func(b []byte) { sum := sha256.Sum256(b); copy(b, sum[:]) }
	one := work(1, hash)
	many := work(workers, hash)
	aesBlock, _ := aes.NewCipher(make([]byte, 32))
	gcm, _ := cipher.NewGCM(aesBlock)
	nonce := make([]byte, gcm.NonceSize())
	cryptoRate := work(1, func(b []byte) {
		binary.LittleEndian.PutUint64(nonce, binary.LittleEndian.Uint64(nonce)+1)
		gcm.Seal(b[:0], nonce, b[:len(b)-gcm.Overhead()], nil)
	})
	results := []report.Metric{
		measurement("cpu", "SHA-256 single worker", "B/s", "32 KiB per hash", one),
		measurement("cpu", "SHA-256 parallel", "B/s", fmt.Sprintf("%d workers, 32 KiB per hash", workers), many),
		measurement("cpu", "AES-256-GCM", "B/s", "single worker, in-place encryption", cryptoRate),
	}
	if one > 0 {
		results = append(results, measurement("cpu", "Parallel speedup", "×", "parallel throughput divided by single-worker throughput", many/one))
	}
	return results
}

func memory(ctx context.Context, available uint64, budget int64) []report.Metric {
	group := "memory"
	n := int(min(uint64(budget), cgroupAvailable(available)/8))
	n -= n % 8
	if n < mib {
		return []report.Metric{failure(group, "Memory benchmark", errors.New("insufficient memory for a safe working set"))}
	}
	a, b := make([]uint64, n/8), make([]uint64, n/8)
	method := fmt.Sprintf("%d bytes per buffer", n)
	run := func(name string, fn func()) report.Metric {
		start := time.Now()
		const repeats = 5
		for i := 0; i < repeats; i++ {
			fn()
		}
		return measurement(group, name, "B/s", method, float64(n*repeats)/time.Since(start).Seconds())
	}
	write := run("Sequential write", func() {
		for i := range a {
			a[i]++
		}
	})
	var sum uint64
	rd := run("Sequential read", func() {
		for _, v := range a {
			sum += v
		}
	})
	cp := run("Copy", func() { copy(b, a); sum += b[len(b)-1] })
	if ctx.Err() != nil {
		return []report.Metric{write, rd, cp}
	}
	for i := range a {
		a[i] = uint64(i)
	}
	rng := rand.New(rand.NewPCG(1, 2))
	rng.Shuffle(len(a), func(i, j int) { a[i], a[j] = a[j], a[i] })
	for i := range a {
		b[a[i]] = a[(i+1)%len(a)]
	}
	start := time.Now()
	var cursor uint64
	steps := min(len(a), 2_000_000)
	for i := 0; i < steps; i++ {
		cursor = b[cursor]
	}
	runtime.KeepAlive(sum)
	runtime.KeepAlive(cursor)
	latency := measurement(group, "Random pointer chase", "ns", method, float64(time.Since(start).Nanoseconds())/float64(steps))
	return []report.Metric{write, rd, cp, latency}
}

func disk(ctx context.Context, dir string, size int64, fio bool) []report.Metric {
	const group = "disk"
	f, err := os.CreateTemp(dir, ".benix-*")
	if err != nil {
		return []report.Metric{failure(group, "Temporary file", err)}
	}
	defer os.Remove(f.Name())
	defer f.Close()
	block := make([]byte, mib)
	rng := rand.New(rand.NewPCG(3, 4))
	for i := 0; i < len(block); i += 8 {
		binary.LittleEndian.PutUint64(block[i:], rng.Uint64())
	}
	start := time.Now()
	for written := int64(0); written < size; written += int64(len(block)) {
		if err := ctx.Err(); err != nil {
			return []report.Metric{failure(group, "Write", err)}
		}
		if _, err := f.Write(block); err != nil {
			return []report.Metric{failure(group, "Write", err)}
		}
	}
	if err = f.Sync(); err != nil {
		return []report.Metric{failure(group, "Sync", err)}
	}
	out := []report.Metric{measurement(group, "Sequential write", "B/s", fmt.Sprintf("%d bytes, buffered write + fsync", size), float64(size)/time.Since(start).Seconds())}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return append(out, failure(group, "Read seek", err))
	}
	start = time.Now()
	for remaining := size; remaining > 0; remaining -= int64(len(block)) {
		if err := ctx.Err(); err != nil {
			return append(out, failure(group, "Read", err))
		}
		if _, err = io.ReadFull(f, block); err != nil {
			return append(out, failure(group, "Read", err))
		}
	}
	out = append(out, measurement(group, "Sequential read", "B/s", fmt.Sprintf("%d bytes, buffered; may be served from cache", size), float64(size)/time.Since(start).Seconds()))
	if fio {
		out = append(out, fioMetric(ctx, f.Name(), size))
	}
	return out
}

func network(ctx context.Context, target string, limit int64) []report.Metric {
	return networkWith(ctx, target, limit, &http.Client{CheckRedirect: noRedirect})
}

func networkWith(ctx context.Context, target string, limit int64, client *http.Client) []report.Metric {
	const group = "network"
	parsed, err := url.ParseRequestURI(target)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return []report.Metric{failure(group, "Endpoint", errors.New("provide an HTTPS download URL without credentials"))}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return []report.Metric{failure(group, "Download", err)}
	}
	req.Header.Set("Accept-Encoding", "identity")
	begin := time.Now()
	response, err := client.Do(req)
	if err != nil {
		return []report.Metric{failure(group, "Download", errors.New("request failed or timed out"))}
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return []report.Metric{failure(group, "Download", fmt.Errorf("HTTP %d", response.StatusCode))}
	}
	headers := time.Since(begin)
	n, err := io.Copy(io.Discard, io.LimitReader(response.Body, limit))
	if err != nil {
		return []report.Metric{failure(group, "Download", errors.New("transfer failed or timed out"))}
	}
	return []report.Metric{
		measurement(group, "Time to response headers", "ms", parsed.Host, float64(headers)/float64(time.Millisecond)),
		measurement(group, "Download throughput", "B/s", fmt.Sprintf("%s, %d bytes transferred, includes connection time", parsed.Host, n), float64(n)/time.Since(begin).Seconds()),
	}
}

func networkUpload(ctx context.Context, target string, limit int64) report.Metric {
	return networkUploadWith(ctx, target, limit, &http.Client{CheckRedirect: noRedirect}, false)
}

func networkUploadWith(ctx context.Context, target string, limit int64, client *http.Client, multipart bool) report.Metric {
	const name = "Upload throughput"
	dest, err := url.ParseRequestURI(target)
	if err != nil || dest.Scheme != "https" || dest.Host == "" || dest.User != nil {
		return failure("network", name, errors.New("provide an HTTPS upload URL without credentials"))
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	random := rand.NewChaCha8([32]byte{1, 2, 3})
	var stream io.Reader = random
	size := limit
	contentType := "application/octet-stream"
	if multipart {
		const boundary = "benix-speed-boundary-772fd54"
		prefix := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"content0\"; filename=\"benix.bin\"\r\nContent-Type: application/octet-stream\r\n\r\n"
		suffix := "\r\n--" + boundary + "--\r\n"
		stream = io.MultiReader(strings.NewReader(prefix), io.LimitReader(random, limit), strings.NewReader(suffix))
		size += int64(len(prefix) + len(suffix))
		contentType = "multipart/form-data; boundary=" + boundary
	}
	body := &uploadBody{LimitedReader: io.LimitedReader{R: stream, N: size}, done: make(chan struct{})}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, body)
	if err != nil {
		return failure("network", name, errors.New("invalid upload request"))
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", contentType)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return failure("network", name, errors.New("upload failed or timed out"))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return failure("network", name, fmt.Errorf("HTTP %d", resp.StatusCode))
	}
	select {
	case <-body.done:
		if body.remaining() != 0 {
			return failure("network", name, errors.New("endpoint responded before the upload completed"))
		}
	case <-ctx.Done():
		return failure("network", name, errors.New("upload timed out"))
	}
	return measurement("network", name, "B/s", fmt.Sprintf("%s, %d-byte POST, includes connection time", dest.Host, limit), float64(limit)/time.Since(start).Seconds())
}

type uploadBody struct {
	io.LimitedReader
	done   chan struct{}
	closed sync.Once
	mu     sync.Mutex
}

func (b *uploadBody) Close() error {
	b.closed.Do(func() { close(b.done) })
	return nil
}

func (b *uploadBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.LimitedReader.Read(p)
}

func (b *uploadBody) remaining() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.N
}
