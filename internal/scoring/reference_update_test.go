package scoring

import (
 "context"
 "crypto/sha256"
 "encoding/json"
 "os"
 "path/filepath"
 "testing"

 lmfpd "github.com/Ikaleio/lm-detector/sdk/go"
)

func TestPinnedNovemberReferenceContainsNewIdentities(t *testing.T) {
 dir:=os.Getenv("CPA_DETECTOR_TEST_DATA")
 if dir=="" {t.Skip("offline fixture required")}
 m:=New(t.TempDir(),nil)
 info,err:=m.Import(context.Background(),dir)
 if err!=nil {t.Fatal(err)}
 if info.SHA256!="72002fd126b9be41bfab515199c07f416e66a18a9e1b529383864d42f4f8453c" {t.Skip("test targets pinned November update")}
 if len(info.Models)!=77 || info.BuiltAt!="2026-11-25T04:42:35.713Z" {t.Fatal("wrong reference metadata")}
 names:=map[string]bool{}
 for _,name:=range info.Models {names[name]=true}
 for _,name:=range []string{"gpt-6.2-astra","gpt-6.2-sol","muse-ember","claude-fable-5.2","gemini-4-carbon","gemini-4-hydrogen","gemini-4-neon","glm-5.4","hy4","hy4-flash","swe-2.1"} {
  if !names[name] {t.Errorf("new identity missing: %s",name)}
 }
}

func TestSDKLoadsLegacyAndUpdatedReferenceWithoutRewritingOldVersion(t *testing.T) {
 oldDir,newDir:=os.Getenv("CPA_DETECTOR_LEGACY_TEST_DATA"),os.Getenv("CPA_DETECTOR_TEST_DATA")
 if oldDir=="" || newDir=="" {t.Skip("old and new offline data required")}
 ctx:=context.Background()
 root:=t.TempDir()
 manager:=New(root,nil)
 old,err:=manager.Import(ctx,oldDir);if err!=nil {t.Fatal(err)}
 oldPath:=filepath.Join(root,"versions",old.Version,"shared_detector.bin")
 original,err:=os.ReadFile(oldPath);if err!=nil {t.Fatal(err)}
 fresh,err:=manager.Import(ctx,newDir);if err!=nil {t.Fatal(err)}
 if old.Version==fresh.Version {t.Fatal("fixture versions are not distinct")}
 current,err:=manager.Current(ctx);if err!=nil||current.Info().Version!=fresh.Version {t.Fatal("new version not activated",err)}
 historical,err:=manager.Get(ctx,old.Version);if err!=nil||len(historical.Info().Models)!=len(old.Models) {t.Fatal("old version no longer loadable",err)}
 after,err:=os.ReadFile(oldPath);if err!=nil||sha256.Sum256(after)!=sha256.Sum256(original) {t.Fatal("upgrade rewrote old fingerprint bytes")}
 // Exercise actual decoding/scoring in both versions, not just file metadata.
 data,err:=os.ReadFile(filepath.Join(oldDir,"fixture.json"));if err!=nil {t.Fatal(err)}
 var fixture []lmfpd.Output
 if json.Unmarshal(data,&fixture)!=nil||len(fixture)==0 {t.Fatal("missing fixture")}
 for _,dir:=range []string{oldDir,newDir} {
  d,err:=lmfpd.Load(ctx,lmfpd.LoadOptions{Sources:[]string{dir}});if err!=nil {t.Fatal(err)}
  result,err:=d.Analyze(fixture[:1],false)
  if err!=nil||result.Decision!="partial"||result.Probability!=nil {t.Fatal("legacy/new single-sample behavior changed",err)}
 }
}
