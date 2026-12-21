package main

import (
	_ "embed"
	"strconv"

	"github.com/soypat/lneto/http/httphi"
)

const maxPoints = 300

//go:embed index.html
var indexPage []byte

func handleIndex(ex *httphi.Exchange) {
	ex.Respond(httphi.StatusOK, "text/html; charset=utf-8", indexPage)
}

func handleLatest(ex *httphi.Exchange) {
	smp, ok := store.Latest()
	if !ok {
		ex.Respond(httphi.StatusOK, "application/json", []byte(`{}`))
		return
	}
	b := append([]byte(nil), `{"t":`...)
	b = strconv.AppendUint(b, uint64(smp.Time), 10)
	b = append(b, `,"c":`...)
	b = strconv.AppendInt(b, int64(smp.Temp), 10)
	b = append(b, `,"h":`...)
	b = strconv.AppendUint(b, uint64(smp.Hum), 10)
	b = append(b, '}')
	ex.Respond(httphi.StatusOK, "application/json", b)
}

func queryUint(ex *httphi.Exchange, key string, def uint32) uint32 {
	v, ok := ex.RequestQueryValue(key)
	if !ok {
		return def
	}
	n, err := strconv.ParseUint(string(v), 10, 32)
	if err != nil {
		return def
	}
	return uint32(n)
}

// handleData returns samples in [from,to] (unix seconds) as parallel arrays,
// decimated to at most maxPoints entries. Temp/hum are in tenths.
func handleData(ex *httphi.Exchange) {
	from := queryUint(ex, "from", 0)
	to := queryUint(ex, "to", 1<<32-1)

	n := 0
	store.Range(from, to, func(Sample) { n++ })
	stride := (n + maxPoints - 1) / maxPoints
	if stride < 1 {
		stride = 1
	}

	ts := make([]byte, 0, 16*maxPoints)
	cs := make([]byte, 0, 6*maxPoints)
	hs := make([]byte, 0, 6*maxPoints)
	i := 0
	store.Range(from, to, func(s Sample) {
		if i%stride == 0 {
			if len(ts) > 0 {
				ts, cs, hs = append(ts, ','), append(cs, ','), append(hs, ',')
			}
			ts = strconv.AppendUint(ts, uint64(s.Time), 10)
			cs = strconv.AppendInt(cs, int64(s.Temp), 10)
			hs = strconv.AppendUint(hs, uint64(s.Hum), 10)
		}
		i++
	})

	b := make([]byte, 0, len(ts)+len(cs)+len(hs)+32)
	b = append(b, `{"t":[`...)
	b = append(b, ts...)
	b = append(b, `],"c":[`...)
	b = append(b, cs...)
	b = append(b, `],"h":[`...)
	b = append(b, hs...)
	b = append(b, `]}`...)
	ex.Respond(httphi.StatusOK, "application/json", b)
}
