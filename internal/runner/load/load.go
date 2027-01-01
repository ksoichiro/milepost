// Package load reads how busy this machine is: its CPU and its memory. The
// values are only shown, so a machine that cannot tell reports none and a
// failure to read is never an error of the runner.
package load

import (
	"context"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	// sampleFor is how long the CPU is watched for one value.
	sampleFor = time.Second
	// readTimeout bounds one reading, with the programs it starts.
	readTimeout = 10 * time.Second
)

// Meter keeps the latest reading. The zero value reads this machine.
type Meter struct {
	// Read replaces the reading of this machine in a test. It returns nil when
	// nothing could be read.
	Read func(ctx context.Context) *model.RunnerLoad

	mu      sync.Mutex
	last    *model.RunnerLoad
	reading bool
}

// Load returns the latest reading, nil when there is none, and begins the next
// one. It does not wait: a reading takes longer than a heartbeat may be held up.
func (m *Meter) Load() *model.RunnerLoad {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.reading {
		m.reading = true
		go m.refresh()
	}
	return m.last
}

func (m *Meter) refresh() {
	read := m.Read
	if read == nil {
		read = readMachine
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	l := read(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.last, m.reading = l, false
}

// combine makes one reading of the parts that could be read.
func combine(cpu int, cpuOK bool, used, total int64, memOK bool) *model.RunnerLoad {
	if !cpuOK && !memOK {
		return nil
	}
	l := &model.RunnerLoad{}
	if cpuOK {
		l.CPUPercent = &cpu
	}
	if memOK {
		l.MemoryUsed, l.MemoryTotal = used, total
	}
	return l
}
