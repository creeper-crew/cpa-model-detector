package app

import (
	"context"
	"cpa-model-detector/internal/detector"
	"cpa-model-detector/internal/host"
	"cpa-model-detector/internal/scoring"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Config struct {
	DataDir          string   `yaml:"data_dir"`
	ManagementURL    string   `yaml:"management_url"`
	ManagementKeyEnv string   `yaml:"management_key_env"`
	BankDir          string   `yaml:"bank_dir"`
	DataSources      []string `yaml:"data_sources"`
	AutoUpdate       bool     `yaml:"auto_update"`
}
type App struct {
	Config      Config
	Store       *detector.Store
	Engine      *detector.Engine
	Host        *host.Host
	Library     *scoring.Manager
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	mu          sync.Mutex
	updating    bool
	updateError string
	autoUpdate  bool
	nextUpdate  time.Time
}

func New(c Config, rpc host.RPC) (*App, error) {
	if c.DataDir == "" {
		c.DataDir = "data/model-detector"
	}
	if c.ManagementURL == "" {
		c.ManagementURL = "http://127.0.0.1:8317"
	}
	if c.ManagementKeyEnv == "" {
		c.ManagementKeyEnv = "CPA_MANAGEMENT_KEY"
	}
	h, err := host.New(rpc, c.ManagementURL, os.Getenv(c.ManagementKeyEnv))
	if err != nil {
		return nil, err
	}
	s, err := detector.OpenStore(filepath.Join(c.DataDir, "history.db"))
	if err != nil {
		return nil, err
	}
	l := scoring.New(filepath.Join(c.DataDir, "library"), c.DataSources)
	// bank_dir bootstraps a new install; never roll back a managed update on restart.
	if c.BankDir != "" {
		if _, statErr := os.Stat(filepath.Join(c.DataDir, "library", "current.json")); os.IsNotExist(statErr) {
			if _, err = l.Import(context.Background(), c.BankDir); err != nil {
				s.Close()
				return nil, err
			}
		} else if statErr != nil {
			s.Close()
			return nil, statErr
		}
	}
	e, err := detector.NewEngine(s, h, l, nil)
	if err != nil {
		s.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{Config: c, Store: s, Engine: e, Host: h, Library: l, ctx: ctx, cancel: cancel, autoUpdate: c.AutoUpdate, nextUpdate: time.Now()}
	if b, err := os.ReadFile(filepath.Join(c.DataDir, "settings.json")); err == nil {
		var v struct {
			AutoUpdate bool `json:"auto_update"`
		}
		if json.Unmarshal(b, &v) == nil {
			a.autoUpdate = v.AutoUpdate
		}
	}
	a.wg.Add(1)
	go a.loop()
	return a, nil
}
func (a *App) loop() {
	defer a.wg.Done()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-tick.C:
			a.Engine.TickSchedules()
			a.Engine.Tick()
			a.mu.Lock()
			update := a.autoUpdate && !a.updating && !time.Now().Before(a.nextUpdate)
			a.mu.Unlock()
			if update {
				_ = a.UpdateLibrary()
			}
		}
	}
}
func (a *App) Close() { a.cancel(); a.Engine.Close(); a.wg.Wait(); _ = a.Store.Close() }
func (a *App) UpdateLibrary() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return errors.New("插件正在关闭")
	}
	if a.updating {
		return errors.New("正在更新指纹库")
	}
	a.updating = true
	a.updateError = ""
	a.nextUpdate = time.Now().Add(24 * time.Hour)
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		ctx, cancel := context.WithTimeout(a.ctx, 90*time.Second)
		defer cancel()
		_, err := a.Library.Update(ctx)
		a.mu.Lock()
		a.updating = false
		if err != nil {
			a.updateError = err.Error()
		}
		a.mu.Unlock()
	}()
	return nil
}
func (a *App) setAuto(on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	b, _ := json.Marshal(map[string]bool{"auto_update": on})
	if err := os.WriteFile(filepath.Join(a.Config.DataDir, "settings.json"), b, 0600); err != nil {
		return err
	}
	a.autoUpdate = on
	return nil
}
