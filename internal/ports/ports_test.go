package ports

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestRangeBasicsAndParse(t *testing.T) {
	def := DefaultRange()
	if def.Min != DefaultMinPort || def.Max != DefaultMaxPort {
		t.Fatalf("DefaultRange() = %+v, want {7000 9000}", def)
	}
	if def.String() != "7000-9000" {
		t.Fatalf("DefaultRange().String() = %q, want %q", def.String(), "7000-9000")
	}
	if err := def.Validate(); err != nil {
		t.Fatalf("DefaultRange().Validate() unexpected error: %v", err)
	}

	valid := []struct {
		input string
		want  Range
		str   string
	}{
		{"7000-9000", Range{Min: 7000, Max: 9000}, "7000-9000"},
		{" 7000 - 9000 ", Range{Min: 7000, Max: 9000}, "7000-9000"},
		{"7878", Range{Min: 7878, Max: 7878}, "7878-7878"},
		{" 1 - 65535 ", Range{Min: 1, Max: 65535}, "1-65535"},
		{"65535", Range{Min: 65535, Max: 65535}, "65535-65535"},
	}

	for _, tc := range valid {
		got, err := ParseRange(tc.input)
		if err != nil {
			t.Errorf("ParseRange(%q) unexpected error: %v", tc.input, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseRange(%q) = %+v, want %+v", tc.input, got, tc.want)
		}
		if got.String() != tc.str {
			t.Errorf("ParseRange(%q).String() = %q, want %q", tc.input, got.String(), tc.str)
		}
	}

	invalid := []string{
		"",
		"   ",
		"0",
		"65536",
		"0-9000",
		"7000-65536",
		"9000-7000",
		"7000-8000-9000",
		"-7000",
		"7000-",
		"abc",
		"7000-xyz",
	}

	for _, input := range invalid {
		if _, err := ParseRange(input); err == nil {
			t.Errorf("ParseRange(%q) expected error, got nil", input)
		}
	}
}

func TestRangeUnmarshalYAML(t *testing.T) {
	type cfg struct {
		PortRange Range `yaml:"port_range"`
	}

	tests := []struct {
		name    string
		yaml    string
		init    Range
		want    Range
		wantErr bool
	}{
		{
			name: "string range",
			yaml: "port_range: \"7000-9000\"\n",
			want: Range{Min: 7000, Max: 9000},
		},
		{
			name: "string range with spaces",
			yaml: "port_range: 7100 - 7200\n",
			want: Range{Min: 7100, Max: 7200},
		},
		{
			name: "string single port",
			yaml: "port_range: \"7878\"\n",
			want: Range{Min: 7878, Max: 7878},
		},
		{
			name: "integer single port",
			yaml: "port_range: 7878\n",
			want: Range{Min: 7878, Max: 7878},
		},
		{
			name: "mapping struct",
			yaml: "port_range:\n  min: 7200\n  max: 7300\n",
			want: Range{Min: 7200, Max: 7300},
		},
		{
			name: "mapping partial override on default",
			yaml: "port_range:\n  min: 7500\n",
			init: DefaultRange(),
			want: Range{Min: 7500, Max: 9000},
		},
		{
			name: "null preserves initial",
			yaml: "port_range: null\n",
			init: DefaultRange(),
			want: DefaultRange(),
		},
		{
			name: "alias node",
			yaml: "base: &r \"8100-8200\"\nport_range: *r\n",
			want: Range{Min: 8100, Max: 8200},
		},
		{
			name:    "invalid reversed range string",
			yaml:    "port_range: \"9000-7000\"\n",
			wantErr: true,
		},
		{
			name:    "invalid reversed range mapping",
			yaml:    "port_range:\n  min: 9000\n  max: 7000\n",
			wantErr: true,
		},
		{
			name:    "invalid sequence node",
			yaml:    "port_range: [7000, 9000]\n",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := cfg{PortRange: tc.init}
			err := yaml.Unmarshal([]byte(tc.yaml), &c)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (range=%+v)", c.PortRange)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.PortRange != tc.want {
				t.Fatalf("got %+v, want %+v", c.PortRange, tc.want)
			}
		})
	}
}

func TestPortProbing(t *testing.T) {
	for _, badPort := range []int{-1, 0, 65536} {
		if IsPortAvailable(badPort) {
			t.Errorf("IsPortAvailable(%d) = true, want false", badPort)
		}
		if IsPortListening("127.0.0.1", badPort, 100*time.Millisecond) {
			t.Errorf("IsPortListening(%d) = true, want false", badPort)
		}
	}

	// Real TCP listener on 127.0.0.1:ephemeral.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp4: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port

	if IsPortAvailable(port) {
		_ = ln.Close()
		t.Fatalf("IsPortAvailable(%d) = true while listener active", port)
	}
	if !IsPortListening("127.0.0.1", port, 500*time.Millisecond) {
		_ = ln.Close()
		t.Fatalf("IsPortListening(127.0.0.1, %d) = false while listener active", port)
	}
	if !IsPortListening("", port, 0) {
		_ = ln.Close()
		t.Fatalf("IsPortListening(\"\", %d) = false while listener active", port)
	}

	_ = ln.Close()

	if !IsPortAvailable(port) {
		t.Fatalf("IsPortAvailable(%d) = false after listener closed", port)
	}
	if IsPortListening("127.0.0.1", port, 200*time.Millisecond) {
		t.Fatalf("IsPortListening(127.0.0.1, %d) = true after listener closed", port)
	}

	// Real wildcard TCP listener.
	lnAll, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatalf("listen tcp wildcard: %v", err)
	}
	portAll := lnAll.Addr().(*net.TCPAddr).Port
	if IsPortAvailable(portAll) {
		_ = lnAll.Close()
		t.Fatalf("IsPortAvailable(%d) = true while wildcard listener active", portAll)
	}
	_ = lnAll.Close()
}

func newTestAllocator(t *testing.T) *Allocator {
	t.Helper()
	dir := t.TempDir()
	return &Allocator{
		LockPath:        filepath.Join(dir, "ports.lock"),
		ReservationPath: filepath.Join(dir, "reservations.json"),
		ReservationTTL:  30 * time.Second,
	}
}

// findFreeContiguousPorts finds count consecutive ports that currently pass IsPortAvailable.
func findFreeContiguousPorts(t *testing.T, count int) int {
	t.Helper()
	for start := 38000; start <= 58000; start += count + 1 {
		ok := true
		for p := start; p < start+count; p++ {
			if !IsPortAvailable(p) {
				ok = false
				break
			}
		}
		if ok {
			return start
		}
	}
	t.Fatalf("could not find %d free contiguous ports", count)
	return 0
}

func TestNewAllocatorDefaults(t *testing.T) {
	a := NewAllocator()
	wantLock := filepath.Join(os.TempDir(), "artcraft-scheduler-ports.lock")
	wantRes := filepath.Join(os.TempDir(), "artcraft-scheduler-reservations.json")
	if DefaultLockPath != wantLock {
		t.Errorf("DefaultLockPath = %q, want %q", DefaultLockPath, wantLock)
	}
	if DefaultReservationPath != wantRes {
		t.Errorf("DefaultReservationPath = %q, want %q", DefaultReservationPath, wantRes)
	}
	if a.LockPath != DefaultLockPath {
		t.Errorf("LockPath = %q, want %q", a.LockPath, DefaultLockPath)
	}
	if a.ReservationPath != DefaultReservationPath {
		t.Errorf("ReservationPath = %q, want %q", a.ReservationPath, DefaultReservationPath)
	}
	if a.ReservationTTL != DefaultReservationTTL {
		t.Errorf("ReservationTTL = %v, want %v", a.ReservationTTL, DefaultReservationTTL)
	}
}

func TestAllocatorScanExcludeOccupiedAndRelease(t *testing.T) {
	alloc := newTestAllocator(t)
	base := findFreeContiguousPorts(t, 4)
	r := Range{Min: base, Max: base + 3}

	// Occupy base with a real TCP listener.
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", base))
	if err != nil {
		t.Fatalf("listen on %d: %v", base, err)
	}
	defer ln.Close()

	// Exclude base+1 -> first allocation should skip base (busy) and base+1 (excluded) -> base+2.
	exclude := map[int]bool{base + 1: true}
	p1, err := alloc.Allocate(r, 0, exclude)
	if err != nil {
		t.Fatalf("Allocate 1 failed: %v", err)
	}
	if p1 != base+2 {
		t.Fatalf("Allocate 1 = %d, want %d", p1, base+2)
	}

	// Second allocation should skip base+2 (reserved) -> base+3.
	p2, err := alloc.Allocate(r, 0, exclude)
	if err != nil {
		t.Fatalf("Allocate 2 failed: %v", err)
	}
	if p2 != base+3 {
		t.Fatalf("Allocate 2 = %d, want %d", p2, base+3)
	}

	// Third allocation has no ports left -> error.
	if _, err := alloc.Allocate(r, 0, exclude); err == nil {
		t.Fatalf("Allocate 3 expected exhaustion error, got nil")
	}

	// Release base+2, then allocate again -> base+2 is returned.
	if err := alloc.Release(p1); err != nil {
		t.Fatalf("Release(%d) failed: %v", p1, err)
	}
	// Idempotent release of non-reserved port.
	if err := alloc.Release(p1); err != nil {
		t.Fatalf("Release(%d) second call failed: %v", p1, err)
	}

	p3, err := alloc.Allocate(r, 0, exclude)
	if err != nil {
		t.Fatalf("Allocate after Release failed: %v", err)
	}
	if p3 != base+2 {
		t.Fatalf("Allocate after Release = %d, want %d", p3, base+2)
	}
}

func TestAllocatorPreferredPort(t *testing.T) {
	alloc := newTestAllocator(t)
	base := findFreeContiguousPorts(t, 3)
	r := Range{Min: base, Max: base + 1}

	// Invalid range or invalid preferred port.
	if _, err := alloc.Allocate(Range{Min: 9000, Max: 7000}, 0, nil); err == nil {
		t.Errorf("expected error for invalid range")
	}
	if _, err := alloc.Allocate(r, -5, nil); err == nil {
		t.Errorf("expected error for negative preferred port")
	}
	if _, err := alloc.Allocate(r, 70000, nil); err == nil {
		t.Errorf("expected error for preferred port > 65535")
	}

	// Preferred port excluded.
	if _, err := alloc.Allocate(r, base, map[int]bool{base: true}); err == nil || !strings.Contains(err.Error(), "exclude") {
		t.Errorf("expected exclude error, got %v", err)
	}

	// Preferred port occupied by real TCP listener.
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", base))
	if err != nil {
		t.Fatalf("listen on %d: %v", base, err)
	}
	if _, err := alloc.Allocate(r, base, nil); err == nil || !strings.Contains(err.Error(), "in use") {
		_ = ln.Close()
		t.Fatalf("expected busy error for occupied preferred port, got %v", err)
	}
	_ = ln.Close()

	// Preferred port outside range r (base+2) succeeds if free.
	got, err := alloc.Allocate(r, base+2, nil)
	if err != nil {
		t.Fatalf("Allocate preferred %d failed: %v", base+2, err)
	}
	if got != base+2 {
		t.Fatalf("got %d, want %d", got, base+2)
	}

	// Preferred port already reserved fails.
	if _, err := alloc.Allocate(r, base+2, nil); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("expected reserved error on duplicate preferred port, got %v", err)
	}
}

func TestAllocatorPrunesExpiredAndDeadPID(t *testing.T) {
	alloc := newTestAllocator(t)
	base := findFreeContiguousPorts(t, 3)
	r := Range{Min: base, Max: base + 2}

	// Create a guaranteed dead PID by running a short-lived command to completion.
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatalf("run helper subprocess: %v", err)
	}
	deadPID := cmd.Process.Pid

	now := time.Now().UTC()
	seed := []Reservation{
		// Live PID, unexpired -> must be preserved and skipped.
		{Port: base, PID: os.Getpid(), ExpiresAt: now.Add(time.Minute)},
		// Live PID, expired -> must be pruned.
		{Port: base + 1, PID: os.Getpid(), ExpiresAt: now.Add(-time.Second)},
		// Dead PID, unexpired -> must be pruned.
		{Port: base + 2, PID: deadPID, ExpiresAt: now.Add(time.Minute)},
	}
	data, err := json.Marshal(seed)
	if err != nil {
		t.Fatalf("marshal seed: %v", err)
	}
	if err := os.WriteFile(alloc.ReservationPath, data, 0o644); err != nil {
		t.Fatalf("write seed: %v", err)
	}

	// Should skip base (live+unexpired) and allocate base+1 (pruned expired).
	p1, err := alloc.Allocate(r, 0, nil)
	if err != nil {
		t.Fatalf("Allocate 1 failed: %v", err)
	}
	if p1 != base+1 {
		t.Fatalf("Allocate 1 = %d, want %d", p1, base+1)
	}

	// Should allocate base+2 (pruned dead PID).
	p2, err := alloc.Allocate(r, 0, nil)
	if err != nil {
		t.Fatalf("Allocate 2 failed: %v", err)
	}
	if p2 != base+2 {
		t.Fatalf("Allocate 2 = %d, want %d", p2, base+2)
	}

	// Verify file contents no longer contain deadPID and hold 3 live reservations.
	raw, err := os.ReadFile(alloc.ReservationPath)
	if err != nil {
		t.Fatalf("read reservations: %v", err)
	}
	var saved []Reservation
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("unmarshal reservations: %v", err)
	}
	if len(saved) != 3 {
		t.Fatalf("expected 3 saved reservations, got %d: %+v", len(saved), saved)
	}
	for _, res := range saved {
		if res.PID == deadPID {
			t.Fatalf("dead PID %d should have been pruned", deadPID)
		}
	}
}

func TestAllocatorConcurrentGoroutines(t *testing.T) {
	alloc := newTestAllocator(t)
	const workers = 10
	base := findFreeContiguousPorts(t, workers)
	r := Range{Min: base, Max: base + workers - 1}

	var wg sync.WaitGroup
	results := make(chan int, workers)
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := alloc.Allocate(r, 0, nil)
			if err != nil {
				errs <- err
				return
			}
			results <- p
		}()
	}
	wg.Wait()
	close(results)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Allocate error: %v", err)
	}

	seen := make(map[int]bool, workers)
	for p := range results {
		if seen[p] {
			t.Fatalf("duplicate port %d allocated concurrently", p)
		}
		seen[p] = true
	}
	if len(seen) != workers {
		t.Fatalf("allocated %d unique ports, want %d", len(seen), workers)
	}
}

func TestIsPIDAliveAndLockFile(t *testing.T) {
	if !isPIDAlive(os.Getpid()) {
		t.Fatalf("isPIDAlive(os.Getpid()) = false, want true")
	}
	for _, bad := range []int{0, -1, -99999} {
		if isPIDAlive(bad) {
			t.Errorf("isPIDAlive(%d) = true, want false", bad)
		}
	}

	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatalf("run helper subprocess: %v", err)
	}
	if isPIDAlive(cmd.Process.Pid) {
		t.Fatalf("isPIDAlive(deadPID %d) = true, want false", cmd.Process.Pid)
	}

	lockPath := filepath.Join(t.TempDir(), "test.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatalf("open lock file: %v", err)
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		t.Fatalf("lockFile failed: %v", err)
	}
	unlockFile(f)
}
