package bench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/marixdev/benix/internal/report"
)

type fioDirection struct {
	Bandwidth *float64 `json:"bw_bytes"`
	KiBPerSec float64  `json:"bw"`
	IOPS      float64  `json:"iops"`
	Latency   *struct {
		Mean float64 `json:"mean"`
	} `json:"clat_ns"`
}

func (d fioDirection) bytesPerSecond() float64 {
	if d.Bandwidth != nil {
		return *d.Bandwidth
	}
	return d.KiBPerSec * 1024
}

type fioJob struct {
	Error int
	Read  fioDirection
	Write fioDirection
}

func runFio(ctx context.Context, binary, dir string, timeout time.Duration, args ...string) (fioJob, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	common := []string{"--name=benix", "--filename=payload", "--direct=1", "--output-format=json"}
	cmd := exec.CommandContext(ctx, binary, append(common, args...)...)
	cmd.Dir = dir
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return fioJob{}, ctx.Err()
	}
	if err != nil {
		return fioJob{}, errors.New("fio failed or direct I/O is unsupported")
	}
	var result struct{ Jobs []fioJob }
	if json.Unmarshal(data, &result) != nil || len(result.Jobs) != 1 || result.Jobs[0].Error != 0 {
		return fioJob{}, errors.New("fio did not return a successful job")
	}
	return result.Jobs[0], nil
}

func detailedDisk(ctx context.Context, dir string) []report.Metric {
	const group = "disk"
	bin, err := exec.LookPath("fio")
	if err != nil {
		return []report.Metric{failure(group, "Direct I/O benchmark", errors.New("fio is unavailable"))}
	}
	dir, err = os.MkdirTemp(dir, ".benix-fio-*")
	if err != nil {
		return []report.Metric{failure(group, "Temporary directory", err)}
	}
	defer os.RemoveAll(dir)

	var out []report.Metric
	var readAvg, writeAvg float64
	var reads, writes int
	const sequential = "fio, direct I/O, 1 GiB, 64 KiB, queue depth 1"
	for round := 1; round <= 3 && ctx.Err() == nil; round++ {
		writeName := fmt.Sprintf("Sequential write run %d", round)
		write, err := runFio(ctx, bin, dir, 90*time.Second, "--rw=write", "--size=1g",
			"--bs=64k", "--ioengine=psync", "--refill_buffers", "--end_fsync=1")
		if err != nil || write.Write.bytesPerSecond() <= 0 {
			out = append(out, failure(group, writeName, fioResultError(err)))
			continue
		}
		writes++
		bw := write.Write.bytesPerSecond()
		writeAvg += bw
		out = append(out, measurement(group, writeName, "B/s", sequential+", end fsync", bw))

		readName := fmt.Sprintf("Sequential read run %d", round)
		read, err := runFio(ctx, bin, dir, 90*time.Second, "--readonly", "--rw=read", "--size=1g",
			"--bs=64k", "--ioengine=psync", "--allow_file_create=0")
		if err != nil || read.Read.bytesPerSecond() <= 0 {
			out = append(out, failure(group, readName, fioResultError(err)))
			continue
		}
		reads++
		bw = read.Read.bytesPerSecond()
		readAvg += bw
		out = append(out, measurement(group, readName, "B/s", sequential, bw))
	}
	if writes > 0 {
		out = append(out, measurement(group, "Sequential write average", "B/s", fmt.Sprintf("%d successful rounds, direct I/O + end fsync", writes), writeAvg/float64(writes)))
	}
	if reads > 0 {
		out = append(out, measurement(group, "Sequential read average", "B/s", fmt.Sprintf("%d successful rounds, direct I/O", reads), readAvg/float64(reads)))
	}
	if writes == 0 || ctx.Err() != nil {
		return out
	}

	latency, err := runFio(ctx, bin, dir, 20*time.Second, "--readonly", "--rw=randread", "--size=256m",
		"--bs=4k", "--ioengine=psync", "--runtime=5", "--time_based", "--allow_file_create=0")
	const latencyMethod = "fio, direct random read, 4 KiB, queue depth 1, 5 s"
	if err != nil || latency.Read.Latency == nil || latency.Read.IOPS <= 0 {
		out = append(out, failure(group, "I/O latency", fioResultError(err)))
	} else {
		out = append(out, measurement(group, "I/O latency", "us", latencyMethod+", mean completion latency", latency.Read.Latency.Mean/1000),
			measurement(group, "Random read IOPS", "IOPS", latencyMethod, latency.Read.IOPS))
	}

	for _, kib := range []int{4, 64, 512, 1024} {
		if ctx.Err() != nil {
			break
		}
		block := strconv.Itoa(kib) + " KiB"
		job, err := runFio(ctx, bin, dir, 30*time.Second, "--rw=randrw", "--rwmixread=50", "--size=256m",
			"--bs="+strconv.Itoa(kib)+"k", "--ioengine=libaio", "--iodepth=64",
			"--runtime=15", "--time_based", "--refill_buffers", "--group_reporting")
		if err != nil || (job.Read.IOPS <= 0 && job.Write.IOPS <= 0) {
			out = append(out, failure(group, block+" mixed random I/O", fioResultError(err)))
			continue
		}
		const method = "fio, direct random R/W 50/50, 1 job, queue depth 64, 256 MiB, 15 s"
		out = append(out,
			measurement(group, block+" read IOPS", "IOPS", method, job.Read.IOPS),
			measurement(group, block+" write IOPS", "IOPS", method, job.Write.IOPS),
			measurement(group, block+" read bandwidth", "B/s", method, job.Read.bytesPerSecond()),
			measurement(group, block+" write bandwidth", "B/s", method, job.Write.bytesPerSecond()))
	}
	return out
}

func fioResultError(err error) error {
	if err != nil {
		return err
	}
	return errors.New("fio returned no measurements for this test")
}
