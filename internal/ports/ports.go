package ports

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultMinPort is the default lower bound (inclusive) for dynamic port allocation.
	DefaultMinPort = 7000
	// DefaultMaxPort is the default upper bound (inclusive) for dynamic port allocation.
	DefaultMaxPort = 9000

	// DefaultLockPath is the default flock file used to serialize port allocation across processes.
	DefaultLockPath = "/tmp/artcraft-scheduler-ports.lock"
	// DefaultReservationPath is the default JSON file storing active cross-process port reservations.
	DefaultReservationPath = "/tmp/artcraft-scheduler-reservations.json"
	// DefaultReservationTTL is the default lifetime of a port reservation.
	DefaultReservationTTL = 30 * time.Second
)

// Range represents an inclusive TCP port range [Min, Max].
type Range struct {
	Min int `yaml:"min" json:"min"`
	Max int `yaml:"max" json:"max"`
}

// DefaultRange returns the default port allocation range (7000-9000).
func DefaultRange() Range {
	return Range{
		Min: DefaultMinPort,
		Max: DefaultMaxPort,
	}
}

// Validate checks that the port range is within 1..65535 and Min <= Max.
func (r Range) Validate() error {
	if r.Min < 1 || r.Min > 65535 {
		return fmt.Errorf("invalid port range min %d: must be between 1 and 65535", r.Min)
	}
	if r.Max < 1 || r.Max > 65535 {
		return fmt.Errorf("invalid port range max %d: must be between 1 and 65535", r.Max)
	}
	if r.Min > r.Max {
		return fmt.Errorf("invalid port range %d-%d: min must be <= max", r.Min, r.Max)
	}
	return nil
}

// String formats the range as "min-max".
func (r Range) String() string {
	return fmt.Sprintf("%d-%d", r.Min, r.Max)
}

// ParseRange parses a port range string such as "7000-9000" (with optional whitespace)
// or a single port such as "7878".
func ParseRange(s string) (Range, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return Range{}, errors.New("empty port range")
	}

	if strings.Contains(trimmed, "-") {
		parts := strings.Split(trimmed, "-")
		if len(parts) != 2 {
			return Range{}, fmt.Errorf("invalid port range %q: expected \"min-max\"", s)
		}
		minStr := strings.TrimSpace(parts[0])
		maxStr := strings.TrimSpace(parts[1])
		minPort, err := strconv.Atoi(minStr)
		if err != nil {
			return Range{}, fmt.Errorf("invalid port range %q: invalid min port %q: %w", s, minStr, err)
		}
		maxPort, err := strconv.Atoi(maxStr)
		if err != nil {
			return Range{}, fmt.Errorf("invalid port range %q: invalid max port %q: %w", s, maxStr, err)
		}
		r := Range{Min: minPort, Max: maxPort}
		if err := r.Validate(); err != nil {
			return Range{}, err
		}
		return r, nil
	}

	port, err := strconv.Atoi(trimmed)
	if err != nil {
		return Range{}, fmt.Errorf("invalid port %q: %w", s, err)
	}
	r := Range{Min: port, Max: port}
	if err := r.Validate(); err != nil {
		return Range{}, err
	}
	return r, nil
}

// UnmarshalYAML decodes a Range from either a scalar ("7000-9000", "7878", 7878)
// or a mapping ({min: 7000, max: 9000}).
func (r *Range) UnmarshalYAML(value *yaml.Node) error {
	for value != nil && value.Kind == yaml.AliasNode && value.Alias != nil {
		value = value.Alias
	}
	if value == nil {
		return nil
	}

	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag == "!!null" {
			return nil
		}
		var raw string
		if err := value.Decode(&raw); err != nil {
			return fmt.Errorf("decode port range scalar: %w", err)
		}
		parsed, err := ParseRange(raw)
		if err != nil {
			return err
		}
		*r = parsed
		return nil

	case yaml.MappingNode:
		type rawRange Range
		raw := rawRange(*r)
		if err := value.Decode(&raw); err != nil {
			return fmt.Errorf("decode port range mapping: %w", err)
		}
		parsed := Range(raw)
		if err := parsed.Validate(); err != nil {
			return err
		}
		*r = parsed
		return nil

	default:
		return fmt.Errorf("invalid port range YAML node kind %v: expected string, integer, or mapping", value.Kind)
	}
}

// IsPortAvailable probes whether a TCP port is currently free to bind on both
// 127.0.0.1 and the wildcard address.
func IsPortAvailable(port int) bool {
	if port < 1 || port > 65535 {
		return false
	}

	ln4, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln4.Close()

	lnAll, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return false
	}
	_ = lnAll.Close()

	return true
}

// IsPortListening attempts a TCP connection to host:port within timeout and
// returns true if the connection succeeds.
func IsPortListening(host string, port int, timeout time.Duration) bool {
	if port < 1 || port > 65535 {
		return false
	}
	if host == "" {
		host = "127.0.0.1"
	}
	if timeout <= 0 {
		timeout = time.Second
	}

	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// Reservation represents a temporary cross-process claim on a TCP port.
type Reservation struct {
	Port      int       `json:"port"`
	PID       int       `json:"pid"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Allocator allocates and tracks temporary port reservations across processes
// using an advisory flock and an atomic reservation file.
type Allocator struct {
	LockPath        string
	ReservationPath string
	ReservationTTL  time.Duration
}

// NewAllocator returns an Allocator configured with deterministic default paths and TTL.
func NewAllocator() *Allocator {
	return &Allocator{
		LockPath:        DefaultLockPath,
		ReservationPath: DefaultReservationPath,
		ReservationTTL:  DefaultReservationTTL,
	}
}

func (a *Allocator) lockPath() string {
	if a != nil && a.LockPath != "" {
		return a.LockPath
	}
	return DefaultLockPath
}

func (a *Allocator) reservationPath() string {
	if a != nil && a.ReservationPath != "" {
		return a.ReservationPath
	}
	return DefaultReservationPath
}

func (a *Allocator) ttl() time.Duration {
	if a != nil && a.ReservationTTL > 0 {
		return a.ReservationTTL
	}
	return DefaultReservationTTL
}

// Allocate chooses and reserves an available port.
//
// If preferred > 0, it verifies preferred is valid (1..65535), not in exclude,
// not currently reserved by a live process, and currently available to bind.
// Otherwise it scans r.Min..r.Max in ascending order for the first port not
// excluded, not reserved, and available to bind.
func (a *Allocator) Allocate(r Range, preferred int, exclude map[int]bool) (int, error) {
	if err := r.Validate(); err != nil {
		return 0, err
	}
	if preferred != 0 && (preferred < 1 || preferred > 65535) {
		return 0, fmt.Errorf("invalid preferred port %d: must be between 1 and 65535", preferred)
	}

	var chosen int
	err := a.withLock(func() error {
		now := time.Now().UTC()
		reservations, _, err := a.loadAndPrune(now)
		if err != nil {
			return err
		}

		active := make(map[int]Reservation, len(reservations))
		for _, res := range reservations {
			active[res.Port] = res
		}

		if preferred > 0 {
			if exclude[preferred] {
				return fmt.Errorf("preferred port %d is in exclude set", preferred)
			}
			if res, reserved := active[preferred]; reserved {
				return fmt.Errorf("preferred port %d is reserved by live process %d until %s", preferred, res.PID, res.ExpiresAt.Format(time.RFC3339))
			}
			if !IsPortAvailable(preferred) {
				return fmt.Errorf("preferred port %d is already in use", preferred)
			}
			chosen = preferred
		} else {
			for p := r.Min; p <= r.Max; p++ {
				if exclude[p] {
					continue
				}
				if _, reserved := active[p]; reserved {
					continue
				}
				if !IsPortAvailable(p) {
					continue
				}
				chosen = p
				break
			}
			if chosen == 0 {
				return fmt.Errorf("no available ports found in range %s", r.String())
			}
		}

		active[chosen] = Reservation{
			Port:      chosen,
			PID:       os.Getpid(),
			ExpiresAt: now.Add(a.ttl()),
		}
		return a.saveReservations(active)
	})
	if err != nil {
		return 0, err
	}
	return chosen, nil
}

// Release removes any reservation for port under the allocator lock.
func (a *Allocator) Release(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid port %d: must be between 1 and 65535", port)
	}

	return a.withLock(func() error {
		now := time.Now().UTC()
		reservations, pruned, err := a.loadAndPrune(now)
		if err != nil {
			return err
		}
		if len(reservations) == 0 && !pruned {
			return nil
		}

		active := make(map[int]Reservation, len(reservations))
		removed := false
		for _, res := range reservations {
			if res.Port == port {
				removed = true
				continue
			}
			active[res.Port] = res
		}
		if !removed && !pruned {
			return nil
		}
		return a.saveReservations(active)
	})
}

func (a *Allocator) withLock(fn func() error) error {
	lockFile := a.lockPath()
	if err := os.MkdirAll(filepath.Dir(lockFile), 0o755); err != nil {
		return fmt.Errorf("create lock dir: %w", err)
	}

	f, err := os.OpenFile(lockFile, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open lock file %q: %w", lockFile, err)
	}
	defer func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}()

	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EINTR) {
			return fmt.Errorf("acquire flock on %q: %w", lockFile, err)
		}
	}

	return fn()
}

func (a *Allocator) loadAndPrune(now time.Time) ([]Reservation, bool, error) {
	resPath := a.reservationPath()
	data, err := os.ReadFile(resPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read reservations %q: %w", resPath, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, false, nil
	}

	var loaded []Reservation
	if err := json.Unmarshal(data, &loaded); err != nil {
		return nil, false, fmt.Errorf("decode reservations %q: %w", resPath, err)
	}

	byPort := make(map[int]Reservation, len(loaded))
	pruned := false
	for _, res := range loaded {
		if res.Port < 1 || res.Port > 65535 {
			pruned = true
			continue
		}
		if !res.ExpiresAt.After(now) {
			pruned = true
			continue
		}
		if !isPIDAlive(res.PID) {
			pruned = true
			continue
		}
		if existing, ok := byPort[res.Port]; ok {
			pruned = true
			if res.ExpiresAt.After(existing.ExpiresAt) {
				byPort[res.Port] = res
			}
			continue
		}
		byPort[res.Port] = res
	}

	out := make([]Reservation, 0, len(byPort))
	for _, res := range byPort {
		out = append(out, res)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Port < out[j].Port
	})
	return out, pruned, nil
}

func (a *Allocator) saveReservations(active map[int]Reservation) error {
	resPath := a.reservationPath()
	dir := filepath.Dir(resPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create reservation dir: %w", err)
	}

	list := make([]Reservation, 0, len(active))
	for _, res := range active {
		list = append(list, res)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Port < list[j].Port
	})

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal reservations: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".reservations-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp reservation file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp reservation file: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp reservation file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp reservation file: %w", err)
	}
	if err := os.Rename(tmpPath, resPath); err != nil {
		return fmt.Errorf("rename temp reservation file to %q: %w", resPath, err)
	}
	cleanup = false
	return nil
}

func isPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err == nil {
		return true
	}
	return errors.Is(err, syscall.EPERM)
}
