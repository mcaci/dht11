# dht11 – Pico 2 W temperature/humidity logger

Reads a DHT11 every 10 minutes, stores samples in on-chip flash (ring buffer, 256 KB ≈ 113 days)
and serves a web page on port 80 with the current values and two charts for a chosen time range.

## Wiring

DHT11 data → GP15 (change `sensorPin` in `main.go`), VCC → 3V3, GND → GND (10k pull-up on data if your module has none).

## Build / flash

Requires TinyGo ≥ 0.40. Hold BOOTSEL while plugging in, then:

```sh
tinygo flash -target=pico2-w -scheduler=tasks -stack-size=8kb -monitor \
  -ldflags="-X main.ssid=MyNetwork -X main.password=MyPassword" .
```

The serial monitor prints the assigned IP; open `http://<ip>/` from the home network.
Time comes from NTP (`pool.ntp.org`, re-synced daily); samples are only recorded once the clock is synced. All times are UTC on the device and shown in the browser's local time.

## API

- `GET /api/latest` → `{"t":unix,"c":tenthsC,"h":tenthsRH}`
- `GET /api/data?from=<unix>&to=<unix>` → `{"t":[...],"c":[...],"h":[...]}` (decimated to ≤300 points)
