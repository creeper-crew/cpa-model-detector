package detector

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"
)

type Schedule struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Enabled         bool       `json:"enabled"`
	Config          RunConfig  `json:"config"`
	Mode            string     `json:"mode"`
	IntervalMinutes int        `json:"interval_minutes"`
	DailyTime       string     `json:"daily_time"`
	Timezone        string     `json:"timezone"`
	NextAt          time.Time  `json:"next_at"`
	LastRunID       string     `json:"last_run_id"`
	LastError       string     `json:"last_error"`
	DeletedAt       *time.Time `json:"deleted_at,omitempty"`
}

func NextSchedule(now time.Time, s Schedule) (time.Time, error) {
	if s.Mode == "interval" {
		if s.IntervalMinutes < 1 || s.IntervalMinutes > 43200 {
			return time.Time{}, errors.New("间隔须为 1–43200 分钟")
		}
		return now.Add(time.Duration(s.IntervalMinutes) * time.Minute), nil
	}
	if s.Mode != "daily" {
		return time.Time{}, errors.New("请选择间隔或每日定时")
	}
	if s.Timezone == "" {
		s.Timezone = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return time.Time{}, errors.New("时区无效")
	}
	t, err := time.Parse("15:04", s.DailyTime)
	if err != nil || len(s.DailyTime) != 5 {
		return time.Time{}, errors.New("每日时间格式应为 HH:MM")
	}
	n := now.In(loc)
	next := time.Date(n.Year(), n.Month(), n.Day(), t.Hour(), t.Minute(), 0, 0, loc)
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next, nil
}
func (s *Store) SaveSchedule(v Schedule) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("INSERT INTO schedules VALUES(?,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", v.ID, b)
	return err
}
func (s *Store) Schedules() ([]Schedule, error) {
	rows, err := s.db.Query("SELECT body FROM schedules WHERE json_extract(CAST(body AS TEXT), '$.deleted_at') IS NULL ORDER BY rowid DESC LIMIT 1000")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Schedule{}
	for rows.Next() {
		var b []byte
		var v Schedule
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &v); err != nil {
			return nil, err
		}
		if v.DeletedAt == nil {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}
func (e *Engine) PutSchedule(v Schedule) (Schedule, error) {
	var err error
	if v.DeletedAt != nil {
		return v, errors.New("已删除的计划请通过撤销删除恢复")
	}
	v.Config, err = NormalizeConfig(v.Config)
	if err != nil {
		return v, err
	}
	if v.Timezone == "" {
		v.Timezone = "Asia/Shanghai"
	}
	next, err := NextSchedule(e.now(), v)
	if err != nil {
		return v, err
	}
	v.Name = strings.TrimSpace(v.Name)
	if len(v.Name) > 120 {
		return v, errors.New("计划名称过长")
	}
	e.scheduleMu.Lock()
	defer e.scheduleMu.Unlock()
	all, err := e.store.Schedules()
	if err != nil {
		return v, err
	}
	if v.ID == "" {
		if len(all) >= 1000 {
			return v, errors.New("计划数量已达上限")
		}
		v.ID = ID()
	} else {
		found := false
		for _, a := range all {
			if a.ID == v.ID {
				found = true
			}
		}
		if !found {
			return v, errors.New("计划不存在")
		}
	}
	v.NextAt = next
	return v, e.store.SaveSchedule(v)
}

// Deletion shares the scheduler lock so a tick cannot re-save a deleted plan.
// Keep the row for undo; runs and their history are independent records.
func (e *Engine) DeleteSchedule(id string) error {
	e.scheduleMu.Lock()
	defer e.scheduleMu.Unlock()
	v, err := e.store.schedule(id)
	if err != nil {
		return err
	}
	if v.DeletedAt != nil {
		return nil
	}
	now := e.now()
	v.Enabled = false
	v.DeletedAt = &now
	return e.store.SaveSchedule(v)
}
func (e *Engine) RestoreSchedule(id string) (Schedule, error) {
	e.scheduleMu.Lock()
	defer e.scheduleMu.Unlock()
	v, err := e.store.schedule(id)
	if err != nil {
		return v, err
	}
	if v.DeletedAt == nil {
		return v, nil
	}
	all, err := e.store.Schedules()
	if err != nil {
		return v, err
	}
	if len(all) >= 1000 {
		return v, errors.New("计划数量已达上限")
	}
	next, err := NextSchedule(e.now(), v)
	if err != nil {
		return v, err
	}
	v.DeletedAt = nil
	v.Enabled = false
	v.NextAt = next
	return v, e.store.SaveSchedule(v)
}
func (s *Store) schedule(id string) (Schedule, error) {
	var v Schedule
	id = strings.TrimSpace(id)
	if id == "" {
		return v, errors.New("请选择计划")
	}
	var b []byte
	if err := s.db.QueryRow("SELECT body FROM schedules WHERE id=?", id).Scan(&b); err != nil {
		return v, errors.New("计划不存在或无法读取")
	}
	err := json.Unmarshal(b, &v)
	return v, err
}
func (e *Engine) TickSchedules() {
	e.scheduleMu.Lock()
	defer e.scheduleMu.Unlock()
	all, err := e.store.Schedules()
	if err != nil {
		return
	}
	for _, s := range all {
		if !s.Enabled || e.now().Before(s.NextAt) {
			continue
		}
		s.NextAt, err = NextSchedule(e.now(), s)
		if err != nil {
			s.Enabled = false
			s.LastError = err.Error()
			_ = e.store.SaveSchedule(s)
			continue
		}
		s.LastError = "计划已触发；若进程在提交期间中断，不自动重复发出"
		if e.store.SaveSchedule(s) != nil {
			continue
		}
		r, err := e.Start(e.ctx, s.Config, "schedule:"+s.ID)
		if err != nil {
			s.LastError = fmt.Sprint(err)
		} else {
			s.LastRunID = r.ID
			s.LastError = ""
		}
		_ = e.store.SaveSchedule(s)
	}
}
