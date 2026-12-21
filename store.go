package main

import (
	"encoding/binary"
	"hash/crc32"
	"machine"
)

// Records are fixed-size and stored in a ring buffer inside the on-chip flash
// area that follows the program image.
//
// Layout (little endian): magic u32 | unix time u32 | temp i16 | hum u16 | crc32 u32
// temp and hum are expressed in tenths (°C and %RH).
const (
	recordSize    = 16
	recordMagic   = 0xD117DA7A
	storeMaxBytes = 256 * 1024 // ~16k samples: 113 days at one sample every 10 minutes
)

type Sample struct {
	Time uint32
	Temp int16
	Hum  uint16
}

type Store struct {
	dev       machine.BlockDevice
	slots     int
	next      int
	eraseSize int
	perSector int
	latest    Sample
	hasLatest bool
}

func NewStore(dev machine.BlockDevice) (*Store, error) {
	size := dev.Size()
	if size > storeMaxBytes {
		size = storeMaxBytes
	}
	es := int(dev.EraseBlockSize())
	size -= size % int64(es)
	s := &Store{
		dev:       dev,
		slots:     int(size) / recordSize,
		eraseSize: es,
		perSector: es / recordSize,
	}
	s.recover()
	return s, nil
}

// recover finds the newest valid record, which defines where the next write goes.
func (s *Store) recover() {
	best := -1
	for i := 0; i < s.slots; i++ {
		smp, ok := s.read(i)
		if ok && (best < 0 || smp.Time >= s.latest.Time) {
			best, s.latest, s.hasLatest = i, smp, true
		}
	}
	s.next = (best + 1) % s.slots
}

func (s *Store) read(slot int) (Sample, bool) {
	var b [recordSize]byte
	if _, err := s.dev.ReadAt(b[:], int64(slot)*recordSize); err != nil {
		return Sample{}, false
	}
	if binary.LittleEndian.Uint32(b[0:]) != recordMagic ||
		binary.LittleEndian.Uint32(b[12:]) != crc32.ChecksumIEEE(b[:12]) {
		return Sample{}, false
	}
	return Sample{
		Time: binary.LittleEndian.Uint32(b[4:]),
		Temp: int16(binary.LittleEndian.Uint16(b[8:])),
		Hum:  binary.LittleEndian.Uint16(b[10:]),
	}, true
}

func (s *Store) isBlank(slot int) bool {
	var b [recordSize]byte
	if _, err := s.dev.ReadAt(b[:], int64(slot)*recordSize); err != nil {
		return false
	}
	for _, v := range b {
		if v != 0xFF {
			return false
		}
	}
	return true
}

// Append writes a sample, erasing the next flash sector when the ring wraps into it.
func (s *Store) Append(smp Sample) error {
	if s.next%s.perSector == 0 || !s.isBlank(s.next) {
		sector := int64(s.next / s.perSector)
		if err := s.dev.EraseBlocks(sector, 1); err != nil {
			return err
		}
	}
	var b [recordSize]byte
	binary.LittleEndian.PutUint32(b[0:], recordMagic)
	binary.LittleEndian.PutUint32(b[4:], smp.Time)
	binary.LittleEndian.PutUint16(b[8:], uint16(smp.Temp))
	binary.LittleEndian.PutUint16(b[10:], smp.Hum)
	binary.LittleEndian.PutUint32(b[12:], crc32.ChecksumIEEE(b[:12]))
	if _, err := s.dev.WriteAt(b[:], int64(s.next)*recordSize); err != nil {
		return err
	}
	s.next = (s.next + 1) % s.slots
	s.latest, s.hasLatest = smp, true
	return nil
}

func (s *Store) Latest() (Sample, bool) { return s.latest, s.hasLatest }

// Range calls fn, oldest first, for each sample with from <= Time <= to.
func (s *Store) Range(from, to uint32, fn func(Sample)) {
	for i := 0; i < s.slots; i++ {
		smp, ok := s.read((s.next + i) % s.slots)
		if ok && smp.Time >= from && smp.Time <= to {
			fn(smp)
		}
	}
}
