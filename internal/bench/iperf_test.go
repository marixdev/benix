package bench

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestIperfPointReportsReceiverThroughputInBothDirections(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	binary := filepath.Join(t.TempDir(), "iperf3")
	fixture := `#!/bin/sh
set -eu
case "$*" in
  "--client 127.0.0.1 --port 5201 --json --parallel 8 --time 10") rate=80000000 ;;
  "--client 127.0.0.1 --port 5201 --json --parallel 8 --time 10 --reverse") rate=160000000 ;;
  *) exit 1 ;;
esac
printf '{"end":{"sum_sent":{"bits_per_second":1},"sum_received":{"bits_per_second":%s}}}\n' "$rate"
`
	if err := os.WriteFile(binary, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	point := iperfPoint(context.Background(), binary, "127.0.0.1:5201")
	if point.Error != "" || point.Upload == nil || point.Download == nil ||
		*point.Upload != 10000000 || *point.Download != 20000000 || point.Latency != nil {
		t.Fatalf("unexpected result: %+v", point)
	}
}
