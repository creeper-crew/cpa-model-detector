package detector

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestDailyScheduleUsesShanghaiAndMovesPastToday(t *testing.T) {
	s := Schedule{Mode: "daily", DailyTime: "09:30", Timezone: "Asia/Shanghai"}
	at := time.Date(2026, 11, 3, 1, 29, 0, 0, time.UTC)
	next, err := NextSchedule(at, s)
	if err != nil || next.UTC().Format(time.RFC3339) != "2026-11-03T01:30:00Z" {
		t.Fatal(next, err)
	}
	next, err = NextSchedule(next, s)
	if err != nil || next.UTC().Format(time.RFC3339) != "2026-11-04T01:30:00Z" {
		t.Fatal(next, err)
	}
}
func TestScheduleValidationRejectsBadTimeAndInterval(t *testing.T) {
	for _, s := range []Schedule{{Mode: "daily", DailyTime: "25:00", Timezone: "Asia/Shanghai"}, {Mode: "interval", IntervalMinutes: 0}, {Mode: "daily", DailyTime: "12:00", Timezone: "missing/zone"}} {
		if _, err := NextSchedule(time.Now(), s); err == nil {
			t.Fatal(s)
		}
	}
}
func TestMissedScheduleRunsOnceAndOverlapIsRecorded(t *testing.T) {
	e, s, h, now := setup(t)
	sch := Schedule{ID: "s1", Name: "daily", Enabled: true, Mode: "interval", IntervalMinutes: 60, Config: RunConfig{SourceID: "account-a", Model: "model-a", Count: 1}, NextAt: now.Add(-24 * time.Hour)}
	if err := s.SaveSchedule(sch); err != nil {
		t.Fatal(err)
	}
	e.TickSchedules()
	e.TickSchedules()
	runs, _ := s.Runs("", "", 20)
	if len(runs) != 1 || h.count() != 0 {
		t.Fatal(runs, h.count())
	}
	*now = now.Add(2 * time.Hour)
	e.TickSchedules()
	schedules, _ := s.Schedules()
	if schedules[0].LastError == "" {
		t.Fatal("overlap not recorded")
	}
	runs, _ = s.Runs("", "", 20)
	if len(runs) != 1 {
		t.Fatal("scheduled overlap created another run")
	}
}

func TestDeleteSerializesWithDueTickAndDoesNotCancelStartedRun(t *testing.T) {
	e, s, _, now := setup(t)
	plan := Schedule{ID: "due", Enabled: true, Mode: "interval", IntervalMinutes: 1, Config: RunConfig{SourceID: "account-a", Model: "model-a", Count: 1}, NextAt: now.Add(-time.Hour)}
	if err := s.SaveSchedule(plan); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); e.TickSchedules() }()
	go func() {
		defer wg.Done()
		if err := e.DeleteSchedule(plan.ID); err != nil {
			t.Error(err)
		}
	}()
	wg.Wait()
	plans, _ := s.Schedules()
	if len(plans) != 0 {
		t.Fatal("tick revived deleted plan")
	}
	runs, _ := s.Runs("", "", 20)
	for _, r := range runs {
		if r.Status != "queued" {
			t.Fatal("delete cancelled a started run", r.Status)
		}
	}
	e.TickSchedules()
	after, _ := s.Runs("", "", 20)
	if len(runs) != len(after) {
		t.Fatal("deleted plan triggered again")
	}
}
func TestDeletedPlansDoNotHideOlderVisiblePlansAtListLimit(t *testing.T) {
	e, s, _, now := setup(t)
	if err := s.SaveSchedule(Schedule{ID: "visible"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		if err := s.SaveSchedule(Schedule{ID: fmt.Sprint("deleted-", i), DeletedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	plans, err := s.Schedules()
	if err != nil || len(plans) != 1 || plans[0].ID != "visible" {
		t.Fatal("tombstones consumed the active plan limit", plans, err)
	}
	if err := e.DeleteSchedule("visible"); err != nil {
		t.Fatal(err)
	}
}
