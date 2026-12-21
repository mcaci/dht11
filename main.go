package main

// Build with -scheduler=tasks (see README).

import (
	"log/slog"
	"machine"
	"net/netip"
	"runtime"
	"time"

	"github.com/soypat/cyw43439"
	"github.com/soypat/cyw43439/examples/cywnet"
	"github.com/soypat/lneto"
	"github.com/soypat/lneto/dns"
	"github.com/soypat/lneto/http/httphi"
	"github.com/soypat/lneto/tcp"
	"github.com/soypat/lneto/x/xnet"
	"tinygo.org/x/drivers/dht"
)

const (
	hostname       = "dht11-pico"
	listenPort     = 80
	httpConns      = 3
	httpConnMem    = 2048
	loopSleep      = 5 * time.Millisecond
	sampleInterval = 10 * time.Minute
	ntpInterval    = 24 * time.Hour
	ntpHost        = "pool.ntp.org"
	sensorPin      = machine.GP28
)

// Set at build time: -ldflags="-X main.ssid=... -X main.password=..."
var (
	ssid     string
	password string
)

var (
	store   *Store
	cystack *cywnet.Stack
)

func main() {
	time.Sleep(2 * time.Second) // time to attach the serial monitor
	logger := slog.New(slog.NewTextHandler(machine.Serial, &slog.HandlerOptions{Level: slog.LevelInfo}))

	var err error
	store, err = NewStore(machine.Flash)
	if err != nil {
		panic("store: " + err.Error())
	}

	devcfg := cyw43439.DefaultWifiConfig()
	devcfg.Logger = logger
	cystack, err = cywnet.NewConfiguredPicoWithStack(ssid, password, devcfg, cywnet.StackConfig{
		Hostname:          hostname,
		MaxActiveTCPPorts: 1,
	})
	if err != nil {
		panic("wifi setup: " + err.Error())
	}
	go loopStack(cystack)

	dhcp, err := cystack.SetupWithDHCP(cywnet.DHCPConfig{})
	if err != nil {
		panic("dhcp: " + err.Error())
	}
	logger.Info("connected", slog.String("addr", netip.AddrFrom4(dhcp.AssignedAddr4).String()))

	go sensorLoop(logger)

	stack := cystack.StackAsync()
	pool, err := stack.NewTCPPool(xnet.TCPPoolConfig{
		PoolSize:           httpConns,
		QueueSize:          3,
		TxBufSize:          12 * 1024,
		RxBufSize:          512,
		EstablishedTimeout: 5 * time.Second,
		ClosingTimeout:     5 * time.Second,
		NewBackoff:         func() lneto.BackoffStrategy { return backoff },
	})
	if err != nil {
		panic("tcp pool: " + err.Error())
	}

	var mux httphi.MuxSlice
	mux.Handle("GET /", handleIndex)
	mux.Handle("GET /api/latest", handleLatest)
	mux.Handle("GET /api/data", handleData)
	var router httphi.Router
	if err = router.Configure(&mux, httphi.DefaultRouterConfig(httpConns, httpConnMem, mux.MaxPathValues())); err != nil {
		panic("router: " + err.Error())
	}

	var listener tcp.Listener
	if err = listener.Reset(listenPort, pool); err != nil {
		panic("listener: " + err.Error())
	}
	if err = stack.RegisterListenerTCP(&listener); err != nil {
		panic("listener register: " + err.Error())
	}
	logger.Info("serving", slog.String("url", "http://"+netip.AddrFrom4(dhcp.AssignedAddr4).String()))

	for {
		if listener.NumberOfReadyToAccept() == 0 {
			time.Sleep(loopSleep)
			pool.CheckTimeouts()
			continue
		}
		conn, err := listener.TryAccept()
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		if err = router.Handle(conn); err != nil {
			conn.Close()
		}
	}
}

// sensorLoop keeps the clock in sync and records one sample every sampleInterval.
func sensorLoop(logger *slog.Logger) {
	time.Sleep(5 * time.Second)
	sensor := dht.New(sensorPin, dht.DHT11)
	lastSync := time.Time{}
	synced := false
	for {
		if !synced || time.Since(lastSync) > ntpInterval {
			if err := syncTime(); err != nil {
				logger.Error("ntp", slog.String("err", err.Error()))
			} else {
				synced, lastSync = true, time.Now()
			}
		}
		if synced {
			err := sensor.ReadMeasurements()
			if err != nil {
				logger.Error("read", slog.String("err", err.Error()))
			}
			temp, hum, err := sensor.Measurements()
			if err != nil {
				logger.Error("dht11 read", slog.String("err", err.Error()))
				// retry sooner
				time.Sleep(10 * time.Second)
				continue
			} else if err = store.Append(Sample{Time: uint32(time.Now().Unix()), Temp: temp, Hum: hum}); err != nil {
				logger.Error("store", slog.String("err", err.Error()))
			}
		}
		if !synced {
			time.Sleep(30 * time.Second) // retry NTP sooner when the clock is unknown
			continue
		}
		time.Sleep(sampleInterval)
	}
}

func syncTime() error {
	rstack := cystack.StackAsync().StackRetrying(cywnet.DefaultStackBackoff)
	var addrs [1]netip.Addr
	n, err := rstack.DoLookupIP(addrs[:], dns.MustNewName(ntpHost), 5*time.Second, 3)
	if err != nil && n == 0 {
		return err
	}
	offset, err := rstack.DoNTP(addrs[0], 5*time.Second, 3)
	if err != nil {
		return err
	}
	runtime.AdjustTimeOffset(int64(offset))
	return nil
}

func loopStack(stack *cywnet.Stack) {
	for {
		send, recv, _ := stack.RecvAndSend()
		if send == 0 && recv == 0 {
			time.Sleep(loopSleep)
		}
	}
}

// backoff is an exponential backoff (1us..5ms) for TCP read/write polling.
func backoff(consecutive uint) time.Duration {
	const maxWait = 5 * uint32(time.Millisecond)
	wait := uint32(time.Microsecond) << min(consecutive, 22)
	if wait > maxWait {
		wait = maxWait
	}
	return time.Duration(wait)
}
