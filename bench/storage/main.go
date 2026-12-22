// Command storage compares storage engines for measurements on Linux.
// Each engine runs in processes of its own, so memory and disk counters do not
// mix.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"nuntius/internal/core/model"
)

const (
	devices = 10
	targets = 5
	reports = 1500
	bulk    = 200_000
)

type engine interface {
	// append returns only after the batch is durable. Repeating it must not
	// store anything twice.
	append(node string, batch []model.Measurement) error
	// scan reads one device and time range in order and returns the count.
	scan(node string, from, to time.Time) (int, error)
	close() error
}

var engines = map[string]func(dir string) (engine, error){
	"daylog": openDaylog, "bbolt": openBolt, "sqlite": openSQLite,
}

// The data ends today, because Nuntius refuses entries past retention.
var start = time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -25)

func node(n int) string { return fmt.Sprintf("node-%032x", n) }

func sample(n, device, target int, at time.Time) model.Measurement {
	return model.Measurement{
		ID:     fmt.Sprintf("msr-%032x", n),
		Series: model.Series{NodeID: node(device), Target: fmt.Sprint("service", target), Family: "ipv4", Metric: "echo_rtt", Unit: "ms"},
		At:     at, IntervalSeconds: 300, Attempts: 4, Values: []float64{12.25, 11.5, 13.125, float64(n%1000) / 8},
	}
}

func report(n int) (string, []model.Measurement) {
	device := n % devices
	at := start.AddDate(0, 0, 20).Add(time.Duration(n/devices) * 5 * time.Minute)
	var batch []model.Measurement
	for t := range targets {
		batch = append(batch, sample(1_000_000+n*targets+t, device, t, at))
	}
	return node(device), batch
}

type result struct {
	Engine        string  `json:"engine"`
	ReportMedian  float64 `json:"report_median_ms"`
	ReportP95     float64 `json:"report_p95_ms"`
	ReportWritten int64   `json:"report_written_bytes"`
	BulkSeconds   float64 `json:"bulk_s"`
	DayMillis     float64 `json:"scan_one_day_ms"`
	AllMillis     float64 `json:"scan_one_device_ms"`
	DiskBytes     int64   `json:"disk_bytes"`
	PeakMiB       float64 `json:"peak_rss_mib"`
	RecoveryMS    float64 `json:"recovery_after_kill_ms"`
	Confirmed     int     `json:"confirmed_before_kill"`
	Lost          int     `json:"lost_after_kill"`
	BinaryBytes   int64   `json:"-"`
}

func main() {
	log.SetFlags(0)
	name := flag.String("engine", "", "run one engine (used internally)")
	phase := flag.String("phase", "", "internal")
	dir := flag.String("dir", os.TempDir(), "directory on the disk to test")
	flag.Parse()
	switch *phase {
	case "":
		compare(*dir)
	case "measure":
		r, err := measure(*name, *dir)
		check(err)
		check(json.NewEncoder(os.Stdout).Encode(r))
	case "write":
		check(writeForever(*name, *dir))
	}
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func child(ctx context.Context, name, phase, dir string) *exec.Cmd {
	self, err := os.Executable()
	check(err)
	cmd := exec.CommandContext(ctx, self, "-engine", name, "-phase", phase, "-dir", dir)
	cmd.Stderr = os.Stderr
	return cmd
}

func compare(root string) {
	fmt.Printf("%s/%s, %d CPUs, %s\n\n", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.Version())
	fmt.Println("| Engine | report median | report p95 | written per report | bulk 200k | one day | one device | on disk | peak memory | recovery | confirmed / lost |")
	fmt.Println("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
	for _, name := range []string{"daylog", "bbolt", "sqlite"} {
		dir, err := os.MkdirTemp(root, "storage-"+name+"-")
		check(err)
		out, err := child(context.Background(), name, "measure", filepath.Join(dir, "a")).Output()
		check(err)
		var r result
		check(json.Unmarshal(out, &r))
		check(crash(name, filepath.Join(dir, "b"), &r))
		fmt.Printf("| %s | %.2f ms | %.2f ms | %.1f KiB | %.1f s | %.1f ms | %.0f ms | %.1f MiB | %.1f MiB | %.1f ms | %d / %d |\n", r.Engine,
			r.ReportMedian, r.ReportP95, float64(r.ReportWritten)/reports/1024, r.BulkSeconds, r.DayMillis, r.AllMillis,
			float64(r.DiskBytes)/(1<<20), r.PeakMiB, r.RecoveryMS, r.Confirmed, r.Lost)
		check(os.RemoveAll(dir))
	}
}

func measure(name, dir string) (result, error) {
	r := result{Engine: name}
	check(os.MkdirAll(dir, 0o700))
	e, err := engines[name](dir)
	if err != nil {
		return r, err
	}
	began := time.Now()
	for n := 0; n < bulk; n += 5000 {
		// One device per batch, as after a long outage.
		var batch []model.Measurement
		device := n / 5000 % devices
		for i := range 5000 {
			step := n/5000/devices*5000 + i
			batch = append(batch, sample(n+i, device, step%targets, start.Add(time.Duration(step/targets)*5*time.Minute)))
		}
		if err := e.append(node(device), batch); err != nil {
			return r, err
		}
	}
	r.BulkSeconds = time.Since(began).Seconds()

	before := written()
	var times []float64
	for n := range reports {
		id, batch := report(n)
		began := time.Now()
		if err := e.append(id, batch); err != nil {
			return r, err
		}
		times = append(times, millis(began))
	}
	r.ReportWritten = written() - before
	slices.Sort(times)
	r.ReportMedian, r.ReportP95 = times[len(times)/2], times[len(times)*95/100]

	day := start.AddDate(0, 0, 5)
	r.DayMillis, err = scans(e, day, day.AddDate(0, 0, 1), 288*targets)
	if err == nil {
		r.AllMillis, err = scans(e, start, start.AddDate(0, 0, 26), bulk/devices+reports/devices*targets)
	}
	if err != nil {
		return r, err
	}
	if err := e.close(); err != nil {
		return r, err
	}
	r.PeakMiB = float64(field("/proc/self/status", "VmHWM:")) / 1024
	err = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			info, statErr := d.Info()
			if statErr != nil {
				return statErr
			}
			r.DiskBytes += info.Size()
		}
		return err
	})
	return r, err
}

func scans(e engine, from, to time.Time, want int) (float64, error) {
	var times []float64
	for i := range 20 {
		began := time.Now()
		n, err := e.scan(node(i%devices), from, to)
		if err != nil {
			return 0, err
		}
		if n != want {
			return 0, fmt.Errorf("read %d measurements, want %d", n, want)
		}
		times = append(times, millis(began))
	}
	slices.Sort(times)
	return times[len(times)/2], nil
}

func writeForever(name, dir string) error {
	check(os.MkdirAll(dir, 0o700))
	e, err := engines[name](dir)
	if err != nil {
		return err
	}
	for n := 0; ; n++ {
		id, batch := report(n % 5000)
		if err := e.append(id, batch); err != nil {
			return err
		}
		fmt.Println(n)
	}
}

// crash kills a writer without warning. SIGKILL does not test power loss: the
// operating system still writes its cache.
func crash(name, dir string, r *result) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := child(ctx, name, "write", dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	time.AfterFunc(3*time.Second, func() { cmd.Process.Kill() })
	last := -1
	for lines := bufio.NewScanner(out); lines.Scan(); {
		if n, err := strconv.Atoi(lines.Text()); err == nil {
			last = n
		}
	}
	_ = cmd.Wait()
	if last < 0 {
		return errors.New(name + ": nothing was confirmed")
	}
	began := time.Now()
	e, err := engines[name](dir)
	if err != nil {
		return err
	}
	// The first write includes any recovery work.
	id, batch := report(last)
	if err := e.append(id, batch); err != nil {
		return err
	}
	r.RecoveryMS = millis(began)
	for n := 0; n <= last && n < 5000; n++ {
		id, batch := report(n)
		found, err := e.scan(id, batch[0].At, batch[0].At.Add(1))
		if err != nil {
			return err
		}
		r.Confirmed += targets
		r.Lost += targets - found
	}
	return e.close()
}

func millis(since time.Time) float64 { return float64(time.Since(since).Microseconds()) / 1000 }

// written returns bytes this process caused to be sent to the disk.
func written() int64 { return field("/proc/self/io", "write_bytes:") }

func field(path, name string) int64 {
	data, err := os.ReadFile(path)
	check(err)
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, name); ok {
			n, err := strconv.ParseInt(strings.Fields(rest)[0], 10, 64)
			check(err)
			return n
		}
	}
	log.Fatalf("%s has no %s", path, name)
	return 0
}
