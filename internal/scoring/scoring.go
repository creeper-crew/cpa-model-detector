package scoring

import (
	"context"
	"cpa-model-detector/internal/detector"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	lmfpd "github.com/Ikaleio/lm-detector/sdk/go"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

type Manager struct {
	root    string
	sources []string
	mu      sync.Mutex
	loaded  map[string]*scorer
}
type scorer struct {
	d    *lmfpd.Detector
	info detector.LibraryInfo
}

func New(root string, sources []string) *Manager {
	return &Manager{root: root, sources: sources, loaded: map[string]*scorer{}}
}
func (s *scorer) Info() detector.LibraryInfo { return s.info }
func (s *scorer) Challenges(n int) ([]detector.Challenge, error) {
	qs, err := lmfpd.GenerateChallenges(n)
	if err != nil {
		return nil, err
	}
	out := make([]detector.Challenge, len(qs))
	for i, q := range qs {
		out[i] = detector.Challenge{Prompt: q.Prompt, ExpectedCount: q.ExpectedCount}
	}
	return out, nil
}
func (s *scorer) Analyze(in []detector.Output) (json.RawMessage, error) {
	o := make([]lmfpd.Output, len(in))
	for i, v := range in {
		o[i] = lmfpd.Output{Text: v.Text, ExpectedCount: v.ExpectedCount}
	}
	a, err := s.d.Analyze(o, false)
	if err != nil {
		return nil, err
	}
	return json.Marshal(a)
}

var versionPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (m *Manager) Current(ctx context.Context) (detector.Scorer, error) {
	b, err := os.ReadFile(filepath.Join(m.root, "current.json"))
	if err != nil {
		return nil, errors.New("尚未加载指纹库，请先下载或导入参考数据")
	}
	var v detector.LibraryInfo
	if json.Unmarshal(b, &v) != nil {
		return nil, errors.New("指纹库版本记录损坏")
	}
	return m.Get(ctx, v.Version)
}
func (m *Manager) Get(ctx context.Context, version string) (detector.Scorer, error) {
	if !versionPattern.MatchString(version) {
		return nil, errors.New("无效的指纹库版本")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.loaded[version]; s != nil {
		return s, nil
	}
	path := filepath.Join(m.root, "versions", version)
	b, err := os.ReadFile(filepath.Join(path, "shared_detector.bin"))
	if err != nil {
		return nil, errors.New("任务绑定的历史指纹库不存在")
	}
	hash := sha256.Sum256(b)
	if hex.EncodeToString(hash[:]) != version {
		return nil, errors.New("指纹库哈希校验失败")
	}
	d, err := lmfpd.Load(ctx, lmfpd.LoadOptions{Sources: []string{path}})
	if err != nil {
		return nil, err
	}
	bankBytes, err := os.ReadFile(filepath.Join(path, "unified_bank.json"))
	if err != nil {
		return nil, err
	}
	info, err := infoFrom(bankBytes, version)
	if err != nil {
		return nil, err
	}
	s := &scorer{d, info}
	m.loaded[version] = s
	return s, nil
}
func infoFrom(bankBytes []byte, version string) (detector.LibraryInfo, error) {
	var b struct {
		BuiltAt string `json:"built_at"`
		Models  []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := json.Unmarshal(bankBytes, &b); err != nil {
		return detector.LibraryInfo{}, err
	}
	info := detector.LibraryInfo{Version: version, SHA256: version, BuiltAt: b.BuiltAt, Models: []string{}}
	for _, v := range b.Models {
		info.Models = append(info.Models, v.ID)
	}
	return info, nil
}
func (m *Manager) install(ctx context.Context, bankBytes, bin []byte) (detector.LibraryInfo, error) {
	hash := sha256.Sum256(bin)
	version := hex.EncodeToString(hash[:])
	base := filepath.Join(m.root, "versions")
	if err := os.MkdirAll(base, 0700); err != nil {
		return detector.LibraryInfo{}, err
	}
	stage, err := os.MkdirTemp(base, ".install-")
	if err != nil {
		return detector.LibraryInfo{}, err
	}
	defer func() {
		_ = os.Remove(filepath.Join(stage, "unified_bank.json"))
		_ = os.Remove(filepath.Join(stage, "shared_detector.bin"))
		_ = os.Remove(stage)
	}()
	if err = os.WriteFile(filepath.Join(stage, "unified_bank.json"), bankBytes, 0600); err != nil {
		return detector.LibraryInfo{}, err
	}
	if err = os.WriteFile(filepath.Join(stage, "shared_detector.bin"), bin, 0600); err != nil {
		return detector.LibraryInfo{}, err
	}
	d, err := lmfpd.Load(ctx, lmfpd.LoadOptions{Sources: []string{stage}})
	if err != nil {
		return detector.LibraryInfo{}, err
	}
	info, err := infoFrom(bankBytes, version)
	if err != nil {
		return info, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dir := filepath.Join(base, version)
	if _, err = os.Stat(dir); err == nil {
		// Historical versions are immutable, including when a version is already cached.
		old, readErr := os.ReadFile(filepath.Join(dir, "shared_detector.bin"))
		if readErr != nil {
			return info, readErr
		}
		oldHash := sha256.Sum256(old)
		if hex.EncodeToString(oldHash[:]) != version {
			return info, errors.New("existing reference version is corrupt; refusing overwrite")
		}
		d, err = lmfpd.Load(ctx, lmfpd.LoadOptions{Sources: []string{dir}})
		if err != nil {
			return info, err
		}
		oldBank, readErr := os.ReadFile(filepath.Join(dir, "unified_bank.json"))
		if readErr != nil {
			return info, readErr
		}
		info, err = infoFrom(oldBank, version)
		if err != nil {
			return info, err
		}
	} else if !os.IsNotExist(err) {
		return info, err
	} else if err = os.Rename(stage, dir); err != nil {
		return info, err
	}
	m.loaded[version] = &scorer{d, info}
	b, err := json.Marshal(info)
	if err != nil {
		return info, err
	}
	return info, atomicFile(filepath.Join(m.root, "current.json"), b)
}
func (m *Manager) Import(ctx context.Context, path string) (detector.LibraryInfo, error) {
	bank, err := os.ReadFile(filepath.Join(path, "unified_bank.json"))
	if err != nil {
		return detector.LibraryInfo{}, err
	}
	bin, err := os.ReadFile(filepath.Join(path, "shared_detector.bin"))
	if err != nil {
		return detector.LibraryInfo{}, err
	}
	return m.install(ctx, bank, bin)
}
func (m *Manager) Update(ctx context.Context) (detector.LibraryInfo, error) {
	if err := os.MkdirAll(m.root, 0700); err != nil {
		return detector.LibraryInfo{}, err
	}
	cache := filepath.Join(m.root, "download-"+detector.ID()+".bin")
	defer os.Remove(cache)
	_, err := lmfpd.Load(ctx, lmfpd.LoadOptions{Sources: m.sources, Cache: cache})
	if err != nil {
		return detector.LibraryInfo{}, err
	}
	b, err := os.ReadFile(cache)
	if err != nil {
		return detector.LibraryInfo{}, fmt.Errorf("下载成功但无法保存缓存: %w", err)
	}
	if len(b) < 4 {
		return detector.LibraryInfo{}, errors.New("下载的缓存不完整")
	}
	size := int(binary.LittleEndian.Uint32(b))
	if size < 2 || size > len(b)-4 {
		return detector.LibraryInfo{}, errors.New("指纹库清单长度错误")
	}
	return m.install(ctx, b[4:4+size], b[4+size:])
}
func atomicFile(path string, b []byte) error {
	tmp := path + "." + detector.ID() + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, path)
}
