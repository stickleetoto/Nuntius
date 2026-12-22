// Command devserver shows the dashboard with simulated devices.
//
//	go run ./internal/web/devserver -dir <empty folder> -devices 100 -days 30
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"nuntius/internal/web"
	"nuntius/internal/web/devdata"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dir := flag.String("dir", "", "empty folder for the simulated hub")
	devices := flag.Int("devices", 14, "number of devices")
	days := flag.Int("days", 30, "days of measurements, at most 30")
	listen := flag.String("listen", web.DefaultListen, "loopback address")
	incidents := flag.Bool("incidents", true, "simulate incidents as well")
	flag.Parse()
	if *dir == "" || *days < 1 || *days > 30 || *devices < 1 {
		flag.Usage()
		return fmt.Errorf("-dir is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	data := devdata.Open(*dir, *devices, *days, time.Now())
	if err := data.Fill(ctx); err != nil {
		return err
	}
	options := web.Options{Listen: *listen, Devices: web.HubDevices{Store: data.Hub}, History: web.NewHubHistory(data.History), Log: os.Stderr}
	if *incidents {
		options.Incidents = data.Incidents()
	}
	server, err := web.New(options)
	if err != nil {
		return err
	}
	fmt.Printf("http://%s after %s\n", server.Addr(), time.Since(data.Now).Round(time.Millisecond))
	go func() {
		// Healthy devices keep reporting, so the page has something to refresh.
		for n := 0; ; n++ {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			if i := n % *devices; i == devdata.WrongClock || i >= devdata.Slow || i == devdata.Incomplete {
				if err := data.Report(ctx, i, time.Now()); err != nil {
					fmt.Fprintln(os.Stderr, err)
				}
			}
		}
	}()
	return server.Run(ctx)
}
