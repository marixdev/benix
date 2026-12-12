package bench

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestCPUUsesMeasuredWorkerThroughput(t *testing.T) {
	m := cpu(context.Background(), 2, 30*time.Millisecond)
	if len(m) != 4 || m[0].Value <= 0 || m[1].Value <= 0 || m[3].Value != m[1].Value/m[0].Value {
		t.Fatalf("unexpected cpu results: %+v", m)
	}
}

func TestDiskRemovesItsTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	results := disk(context.Background(), dir, mib, false)
	if len(results) != 2 || results[0].Error != "" || results[1].Error != "" {
		t.Fatalf("unexpected disk results: %+v", results)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("temporary file was not removed: %v %v", files, err)
	}
}
