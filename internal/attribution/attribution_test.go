// SPDX-License-Identifier: AGPL-3.0-only

package attribution

import (
	"context"
	"testing"
	"time"

	"github.com/aixart12/tokenhaus/internal/model"
)

var t0 = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func flatRate(perHour int64) RateFunc {
	return func(string, string, time.Time) (int64, bool) { return perHour, true }
}

func sum(rows []model.Allocation) int64 {
	var s int64
	for _, r := range rows {
		s += r.CostMUSD
	}
	return s
}

func TestWindowCostSumsToHour(t *testing.T) {
	for _, rate := range []int64{0, 1, 59, 2_000_000, 3_333_333} {
		var total int64
		for m := range 60 {
			total += WindowCost(rate, t0.Add(time.Duration(m)*time.Minute))
		}
		if total != rate {
			t.Errorf("rate %d: minutes sum to %d", rate, total)
		}
	}
}

func TestWindow(t *testing.T) {
	ev := func(customer string, in, out int64) model.UsageEvent {
		return model.UsageEvent{Deployment: "llama", CustomerID: customer, Feature: "chat", Model: "llama-3",
			InputTokens: in, OutputTokens: out}
	}
	sample := func(gpu string, busy float64) model.GPUSample {
		return model.GPUSample{Time: t0, GPUUUID: gpu, Node: "n1", Deployment: "llama", Busy: busy}
	}
	// 6,000,000 per hour = 100,000 per minute, which divides evenly.
	rate := flatRate(6_000_000)

	t.Run("busy cost split by tokens, rest idle", func(t *testing.T) {
		rows, gaps := Window(t0, []model.GPUSample{sample("g1", 0.4), sample("g1", 0.6)},
			[]model.UsageEvent{ev("acme", 100, 200), ev("beta", 50, 50), {CustomerID: "api", InputTokens: 9}}, rate)
		if len(gaps) != 0 {
			t.Fatalf("gaps %v", gaps)
		}
		got := map[string]int64{}
		for _, r := range rows {
			got[r.CustomerID] = r.CostMUSD
		}
		// busy 0.5 -> idle 50,000; busy 50,000 split 300:100.
		want := map[string]int64{model.Idle: 50_000, "acme": 37_500, "beta": 12_500}
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s = %d, want %d", k, got[k], v)
			}
		}
	})

	t.Run("busy with no requests is unattributed", func(t *testing.T) {
		rows, _ := Window(t0, []model.GPUSample{sample("g1", 1)}, nil, rate)
		if len(rows) != 1 || rows[0].CustomerID != model.Unattributed || rows[0].CostMUSD != 100_000 {
			t.Fatalf("rows %+v", rows)
		}
	})

	t.Run("no rate is a gap, not zero", func(t *testing.T) {
		rows, gaps := Window(t0, []model.GPUSample{sample("g1", 1)}, nil,
			func(string, string, time.Time) (int64, bool) { return 0, false })
		if len(rows) != 0 || len(gaps) != 1 {
			t.Fatalf("rows %v gaps %v", rows, gaps)
		}
	})

	t.Run("odd numbers still reconcile", func(t *testing.T) {
		rows, _ := Window(t0.Add(7*time.Minute), []model.GPUSample{sample("g1", 0.37), sample("g2", 0.91)},
			[]model.UsageEvent{ev("a", 1, 0), ev("b", 1, 0), ev("c", 1, 0)}, flatRate(1_234_567))
		want := 2 * WindowCost(1_234_567, t0.Add(7*time.Minute))
		if got := sum(rows); got != want {
			t.Errorf("rows sum to %d, want %d", got, want)
		}
	})
}

// fakeStore is an in-memory Store for the job loop.
type fakeStore struct {
	watermark *time.Time
	samples   []model.GPUSample
	written   map[time.Time][]model.Allocation
}

func (f *fakeStore) WithLock(ctx context.Context, fn func(context.Context) error) (bool, error) {
	return true, fn(ctx)
}

func (f *fakeStore) Watermark(context.Context) (time.Time, bool, error) {
	if f.watermark == nil {
		return time.Time{}, false, nil
	}
	return *f.watermark, true, nil
}

func (f *fakeStore) EarliestGPUSample(context.Context) (time.Time, bool, error) {
	if len(f.samples) == 0 {
		return time.Time{}, false, nil
	}
	return f.samples[0].Time, true, nil
}

func (f *fakeStore) GPUInWindow(_ context.Context, from, to time.Time) ([]model.GPUSample, error) {
	var out []model.GPUSample
	for _, s := range f.samples {
		if !s.Time.Before(from) && s.Time.Before(to) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeStore) SelfHostedUsageInWindow(context.Context, time.Time, time.Time) ([]model.UsageEvent, error) {
	return nil, nil
}

func (f *fakeStore) ReplaceAllocations(_ context.Context, w time.Time, rows []model.Allocation) error {
	f.written[w] = rows
	next := w.Add(WindowSize)
	f.watermark = &next
	return nil
}

func TestJobRun(t *testing.T) {
	st := &fakeStore{written: map[time.Time][]model.Allocation{}, samples: []model.GPUSample{
		{Time: t0.Add(30 * time.Second), GPUUUID: "g", Busy: 0},
		{Time: t0.Add(90 * time.Second), GPUUUID: "g", Busy: 0},
	}}
	job := &Job{Store: st, Rate: flatRate(6_000_000)}

	// At 12:05 with 3 minutes lateness, windows 12:00 and 12:01 are closed.
	n, err := job.Run(context.Background(), t0.Add(5*time.Minute))
	if err != nil || n != 2 {
		t.Fatalf("n = %d err = %v, want 2 windows", n, err)
	}
	if got := sum(st.written[t0]); got != 100_000 {
		t.Errorf("12:00 idle = %d, want 100000", got)
	}
	// A second run at the same time has nothing new to do.
	if n, _ := job.Run(context.Background(), t0.Add(5*time.Minute)); n != 0 {
		t.Errorf("rerun wrote %d windows, want 0", n)
	}
}
