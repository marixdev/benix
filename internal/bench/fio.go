package bench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/marixdev/benix/internal/report"
)

func fioMetric(ctx context.Context, path string, size int64) report.Metric {
	const name = "Random read IOPS"
	bin, err := exec.LookPath("fio")
	if err != nil {
		return failure("disk", name, errors.New("fio is unavailable"))
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, bin, "--readonly", "--name=benix", "--filename="+path,
		"--rw=randread", "--bs=4k", "--iodepth=1", "--ioengine=psync", "--direct=1",
		"--size="+fmt.Sprint(size), "--runtime=5", "--time_based", "--output-format=json").Output()
	if err != nil {
		return failure("disk", name, errors.New("fio failed or direct I/O is unsupported on this filesystem"))
	}
	var result struct {
		Jobs []struct {
			Error int
			Read  struct{ IOPS float64 }
		}
	}
	if json.Unmarshal(data, &result) != nil || len(result.Jobs) != 1 || result.Jobs[0].Error != 0 {
		return failure("disk", name, errors.New("fio did not return a valid job"))
	}
	return measurement("disk", name, "IOPS", "fio, direct I/O, 4 KiB, queue depth 1", result.Jobs[0].Read.IOPS)
}
