package backup

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/agent-0key/agent-0key/internal/store"
)

func TestAppBackupRoundTripAndAutoBackup(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Dir: dir}

	d, err := s.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	d.Providers = []store.Provider{{ID: "prv_1", Name: "Acme", URL: "https://acme.example"}}
	if err := s.Save(d); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := s.SetSecret("key:key_1", "sk-secret-1234567890"); err != nil {
		t.Fatalf("set secret: %v", err)
	}

	mgr := NewAppManager(dir)

	// Export with keys
	exported, err := mgr.Export(s, true)
	if err != nil {
		t.Fatalf("export: %v", err)
	}

	// Create manual backup
	entry, err := mgr.Create(s, "manual", true, 5)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if entry.Providers != 1 || !entry.IncludeKeys {
		t.Fatalf("unexpected entry: %+v", entry)
	}

	// Mutate store
	d.Providers = nil
	if err := s.Save(d); err != nil {
		t.Fatalf("save mutated: %v", err)
	}
	if err := s.ReplaceSecrets(map[string]string{}); err != nil {
		t.Fatalf("clear secrets: %v", err)
	}

	// Restore from backup entry
	if _, err := mgr.Restore(s, entry.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	d2, _ := s.Load()
	if len(d2.Providers) != 1 || d2.Providers[0].Name != "Acme" {
		t.Fatalf("expected restored provider, got %+v", d2.Providers)
	}
	sec, err := s.GetSecret("key:key_1")
	if err != nil || sec != "sk-secret-1234567890" {
		t.Fatalf("expected restored secret, got %q err=%v", sec, err)
	}

	// Import exported bundle
	if _, err := mgr.Import(s, exported); err != nil {
		t.Fatalf("import: %v", err)
	}

	// Backup-on-change summary diff test
	dBefore := &store.Data{Version: 1, GatewayPort: 4100}
	dAfter := &store.Data{
		Version:     1,
		GatewayPort: 4100,
		Providers:   []store.Provider{{ID: "prv_1", Name: "Acme", URL: "https://acme.example"}},
	}
	if sum := SummarizeDataDiff(dBefore, dAfter); sum != "Added provider Acme" {
		t.Fatalf("unexpected diff summary: %q", sum)
	}
	if sum := SummarizeDataDiff(dAfter, dAfter); sum != "" {
		t.Fatalf("expected empty diff summary for identical data, got %q", sum)
	}

	// Delete works
	if err := mgr.Delete(entry.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := mgr.Delete("../evil"); err == nil {
		t.Fatalf("expected path traversal delete to fail")
	}
}

func TestAppBackupSelectiveRestoreProvidersAndAgents(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Dir: dir}
	mgr := NewAppManager(dir)

	// Set up initial state (backup snapshot will capture this):
	// Provider prv_1 (key_1: m1, m2) + prv_2 (key_2: m3)
	// Agent agt_1 referencing valid (key_1/m1) and to-be-deleted (key_1/m2, key_2/m3) models
	initial := &store.Data{
		Version:     1,
		GatewayPort: 4100,
		Providers: []store.Provider{
			{
				ID: "prv_1", Name: "Alpha", URL: "https://alpha.example",
				Keys: []store.Key{{
					ID: "key_1", Name: "default", SecretRef: "key:key_1",
					Models: []store.Model{{ID: "m1", Enabled: true}, {ID: "m2", Enabled: true}},
				}},
			},
			{
				ID: "prv_2", Name: "Beta", URL: "https://beta.example",
				Keys: []store.Key{{
					ID: "key_2", Name: "default", SecretRef: "key:key_2",
					Models: []store.Model{{ID: "m3", Enabled: true}},
				}},
			},
		},
		Agents: []store.AgentConfig{{
			ID: "agt_1", Name: "claude-code", Type: store.AgentClaudeCode, ConfigPath: "/tmp/claude/settings.json",
			GatewayKeyRef: "gateway:agt_1",
			DefaultModel:  &store.ModelRef{KeyID: "key_2", ModelID: "m3"},
			Models: []store.ModelRef{
				{KeyID: "key_1", ModelID: "m1"},
				{KeyID: "key_1", ModelID: "m2"},
				{KeyID: "key_2", ModelID: "m3"},
			},
			ModelOrder: []store.ModelRef{
				{KeyID: "key_2", ModelID: "m3"},
				{KeyID: "key_1", ModelID: "m1"},
			},
			HiddenModels: []store.ModelRef{
				{KeyID: "key_1", ModelID: "m2"},
				{KeyID: "key_1", ModelID: "m1"},
			},
			TierMap: map[string]store.ModelRef{
				"opus":   {KeyID: "key_2", ModelID: "m3"},
				"sonnet": {KeyID: "key_1", ModelID: "m1"},
			},
		}},
	}
	if err := s.SaveWithoutHook(initial); err != nil {
		t.Fatalf("save initial: %v", err)
	}
	if err := s.ReplaceSecrets(map[string]string{
		"key:key_1":     "sk-alpha-1111",
		"key:key_2":     "sk-beta-2222",
		"gateway:agt_1": "0key-gw-1111",
		"proxy:pass":    "keep-proxy-pass",
	}); err != nil {
		t.Fatalf("secrets: %v", err)
	}

	rawBundle, err := mgr.Export(s, true)
	if err != nil {
		t.Fatalf("export: %v", err)
	}

	// Mutate current state: only prv_1 with key_1/m1 remains (prv_2/key_2 and model m2 removed);
	// agent is replaced with agt_cur; GatewayPort changed to 4200.
	current := &store.Data{
		Version:     1,
		GatewayPort: 4200,
		Providers: []store.Provider{{
			ID: "prv_1", Name: "Alpha", URL: "https://alpha.example",
			Keys: []store.Key{{
				ID: "key_1", Name: "default", SecretRef: "key:key_1",
				Models: []store.Model{{ID: "m1", Enabled: true}},
			}},
		}},
		Agents: []store.AgentConfig{{
			ID: "agt_cur", Name: "codex", Type: store.AgentCodex, GatewayKeyRef: "gateway:agt_cur",
		}},
	}
	if err := s.SaveWithoutHook(current); err != nil {
		t.Fatalf("save current: %v", err)
	}
	if err := s.ReplaceSecrets(map[string]string{
		"key:key_1":       "sk-alpha-current",
		"gateway:agt_cur": "0key-gw-cur",
		"proxy:pass":      "keep-proxy-pass",
	}); err != nil {
		t.Fatalf("secrets current: %v", err)
	}

	// 1) Restore AGENTS ONLY: providers & settings stay current, dangling refs pruned.
	if _, err := mgr.ImportWithOptions(s, rawBundle, RestoreOptions{Scope: RestoreScopeAgents}); err != nil {
		t.Fatalf("import agents only: %v", err)
	}
	got, err := s.Load()
	if err != nil {
		t.Fatalf("load after agents restore: %v", err)
	}
	if got.GatewayPort != 4200 {
		t.Fatalf("expected gateway port 4200 preserved, got %d", got.GatewayPort)
	}
	if len(got.Providers) != 1 || len(got.Providers[0].Keys[0].Models) != 1 {
		t.Fatalf("expected current providers preserved, got %+v", got.Providers)
	}
	if len(got.Agents) != 1 || got.Agents[0].ID != "agt_1" {
		t.Fatalf("expected restored agt_1, got %+v", got.Agents)
	}
	a := got.Agents[0]
	if a.DefaultModel != nil {
		t.Fatalf("expected dangling DefaultModel cleared, got %+v", a.DefaultModel)
	}
	if len(a.Models) != 1 || a.Models[0] != (store.ModelRef{KeyID: "key_1", ModelID: "m1"}) {
		t.Fatalf("expected only valid model ref kept in Models, got %+v", a.Models)
	}
	if len(a.ModelOrder) != 1 || a.ModelOrder[0] != (store.ModelRef{KeyID: "key_1", ModelID: "m1"}) {
		t.Fatalf("expected only valid model ref kept in ModelOrder, got %+v", a.ModelOrder)
	}
	if len(a.HiddenModels) != 1 || a.HiddenModels[0] != (store.ModelRef{KeyID: "key_1", ModelID: "m1"}) {
		t.Fatalf("expected only valid model ref kept in HiddenModels, got %+v", a.HiddenModels)
	}
	if len(a.TierMap) != 1 || a.TierMap["sonnet"] != (store.ModelRef{KeyID: "key_1", ModelID: "m1"}) {
		t.Fatalf("expected only valid sonnet tier kept, got %+v", a.TierMap)
	}
	// Provider secret and proxy secret must remain untouched; agent gateway secret restored.
	if v, _ := s.GetSecret("key:key_1"); v != "sk-alpha-current" {
		t.Fatalf("expected provider secret preserved, got %q", v)
	}
	if v, _ := s.GetSecret("gateway:agt_1"); v != "0key-gw-1111" {
		t.Fatalf("expected restored agent gateway secret, got %q", v)
	}
	if v, _ := s.GetSecret("proxy:pass"); v != "keep-proxy-pass" {
		t.Fatalf("expected proxy secret preserved, got %q", v)
	}

	// 2) Restore PROVIDERS ONLY: current agents & settings stay, providers & key secrets restored.
	if err := s.SaveWithoutHook(current); err != nil {
		t.Fatalf("reset current: %v", err)
	}
	if err := s.ReplaceSecrets(map[string]string{
		"key:key_1":       "sk-alpha-current",
		"gateway:agt_cur": "0key-gw-cur",
		"proxy:pass":      "keep-proxy-pass",
	}); err != nil {
		t.Fatalf("reset secrets: %v", err)
	}
	if _, err := mgr.ImportWithOptions(s, rawBundle, RestoreOptions{Scope: RestoreScopeProviders}); err != nil {
		t.Fatalf("import providers only: %v", err)
	}
	got2, err := s.Load()
	if err != nil {
		t.Fatalf("load after providers restore: %v", err)
	}
	if got2.GatewayPort != 4200 {
		t.Fatalf("expected gateway port 4200 preserved, got %d", got2.GatewayPort)
	}
	if len(got2.Agents) != 1 || got2.Agents[0].ID != "agt_cur" {
		t.Fatalf("expected current agt_cur preserved, got %+v", got2.Agents)
	}
	if len(got2.Providers) != 2 {
		t.Fatalf("expected 2 restored providers, got %+v", got2.Providers)
	}
	if v, _ := s.GetSecret("key:key_1"); v != "sk-alpha-1111" {
		t.Fatalf("expected restored key_1 secret, got %q", v)
	}
	if v, _ := s.GetSecret("key:key_2"); v != "sk-beta-2222" {
		t.Fatalf("expected restored key_2 secret, got %q", v)
	}
	if v, _ := s.GetSecret("gateway:agt_cur"); v != "0key-gw-cur" {
		t.Fatalf("expected current agent gateway secret preserved, got %q", v)
	}
	if v, _ := s.GetSecret("proxy:pass"); v != "keep-proxy-pass" {
		t.Fatalf("expected proxy secret preserved, got %q", v)
	}
}

func TestAppBackupRecordsOSAndCrossOSHomeMapping(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Dir: dir}
	mgr := NewAppManager(dir)

	if err := s.SaveWithoutHook(&store.Data{Version: 1, GatewayPort: 4100}); err != nil {
		t.Fatalf("save: %v", err)
	}
	entry, err := mgr.Create(s, "manual", false, 5)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if entry.OS != runtime.GOOS {
		t.Fatalf("expected entry.OS=%q, got %q", runtime.GOOS, entry.OS)
	}

	// Cross-OS bundle: macOS -> Windows
	macBundle := AppBundle{
		FormatVersion: AppBundleFormatVersion,
		ExportedAt:    time.Now().UTC(),
		OS:            "darwin",
		HomeDir:       "/Users/alice",
		Data: store.Data{
			Version:     1,
			GatewayPort: 4100,
			Agents: []store.AgentConfig{
				{ID: "agt_1", Name: "claude-code", Type: store.AgentClaudeCode, ConfigPath: "/Users/alice/.claude/settings.json"},
				{ID: "agt_2", Name: "pi", Type: store.AgentPi, ConfigPath: "/Users/alice/.pi/agent"},
				{ID: "agt_3", Name: "custom", Type: store.AgentOpenCode, ConfigPath: "/opt/shared/opencode.jsonc"},
			},
		},
	}
	rawMac, err := json.Marshal(macBundle)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := mgr.ImportWithOptions(s, rawMac, RestoreOptions{
		Scope:         RestoreScopeAll,
		MapHomeDir:    true,
		TargetOS:      "windows",
		TargetHomeDir: `C:\Users\bob`,
	}); err != nil {
		t.Fatalf("import mac->win: %v", err)
	}
	got, _ := s.Load()
	if got.Agents[0].ConfigPath != `C:\Users\bob\.claude\settings.json` {
		t.Fatalf("unexpected win claude path: %q", got.Agents[0].ConfigPath)
	}
	if got.Agents[1].ConfigPath != `C:\Users\bob\.pi\agent` {
		t.Fatalf("unexpected win pi path: %q", got.Agents[1].ConfigPath)
	}
	if got.Agents[2].ConfigPath != "/opt/shared/opencode.jsonc" {
		t.Fatalf("expected non-home path unchanged, got %q", got.Agents[2].ConfigPath)
	}

	// Cross-OS bundle: Windows -> Linux (case-insensitive Windows drive/home match)
	winBundle := AppBundle{
		FormatVersion: AppBundleFormatVersion,
		ExportedAt:    time.Now().UTC(),
		OS:            "windows",
		HomeDir:       `C:\Users\Bob`,
		Data: store.Data{
			Version:     1,
			GatewayPort: 4100,
			Agents: []store.AgentConfig{
				{ID: "agt_1", Name: "dsh", Type: store.AgentDSH, ConfigPath: `c:\users\bob\.dsh\profiles\web\cordis.patch.yml`},
			},
		},
	}
	rawWin, _ := json.Marshal(winBundle)
	if _, err := mgr.ImportWithOptions(s, rawWin, RestoreOptions{
		Scope:         RestoreScopeAll,
		MapHomeDir:    true,
		TargetOS:      "linux",
		TargetHomeDir: "/home/charlie",
	}); err != nil {
		t.Fatalf("import win->linux: %v", err)
	}
	got2, _ := s.Load()
	if got2.Agents[0].ConfigPath != "/home/charlie/.dsh/profiles/web/cordis.patch.yml" {
		t.Fatalf("unexpected linux dsh path: %q", got2.Agents[0].ConfigPath)
	}

	// Fallback without HomeDir recorded (only OS recorded)
	if p := RemapHomePath("/Users/alice/.config/opencode/opencode.jsonc", "darwin", "", "linux", "/home/dev"); p != "/home/dev/.config/opencode/opencode.jsonc" {
		t.Fatalf("unexpected fallback remap: %q", p)
	}
	if p := RemapHomePath(`C:\Users\alice\.codex\config.toml`, "windows", "", "darwin", "/Users/dev"); p != "/Users/dev/.codex/config.toml" {
		t.Fatalf("unexpected windows fallback remap: %q", p)
	}
}

func TestAgentBackupDeleteAndPrunePreservesOldest(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(dir)
	cfgFile := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(cfgFile, []byte(`{"v":0}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	var ids []string
	for i := 0; i < 4; i++ {
		e, err := mgr.Snapshot("agt_1", "claude-code", "apply", "snap", []string{cfgFile})
		if err != nil {
			t.Fatalf("snapshot %d: %v", i, err)
		}
		ids = append(ids, e.ID)
		time.Sleep(2 * time.Millisecond)
	}

	removed, err := mgr.Prune(2)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if removed != 2 {
		t.Fatalf("expected 2 removed, got %d", removed)
	}
	remaining, _ := mgr.List("agt_1")
	if len(remaining) != 2 {
		t.Fatalf("expected 2 remaining, got %d", len(remaining))
	}
	// Oldest (ids[0]) must be preserved!
	foundOldest := false
	for _, r := range remaining {
		if r.ID == ids[0] {
			foundOldest = true
		}
	}
	if !foundOldest {
		t.Fatalf("expected oldest pre-takeover backup %s to be preserved, got %+v", ids[0], remaining)
	}

	if err := mgr.Delete(remaining[0].ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	deleted, err := mgr.DeleteAll("agt_1")
	if err != nil || deleted != 1 {
		t.Fatalf("expected DeleteAll to remove 1 remaining snapshot, got %d err=%v", deleted, err)
	}
	after, _ := mgr.List("agt_1")
	if len(after) != 0 {
		t.Fatalf("expected 0 remaining after DeleteAll, got %d", len(after))
	}
}

func TestEncryptedLocalBackupAndPasswordExport(t *testing.T) {
	dir := t.TempDir()
	st := &store.Store{Dir: dir, BackupDir: dir}

	const masterPW = "vault-master-pass-123"
	const secretVal = "sk-super-secret-live-key-9876543210"
	if err := st.SetupVault(masterPW); err != nil {
		t.Fatal(err)
	}
	d, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.AddProvider("acme", "https://api.acme.test"); err != nil {
		t.Fatal(err)
	}
	ref, err := d.AddKey("acme", "prod", "default", secretVal)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSecret(ref, secretVal); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveWithoutHook(d); err != nil {
		t.Fatal(err)
	}

	mgr := NewAppManager(st.BackupBaseDir())

	// 1. Local on-disk backup MUST NOT contain plaintext API key.
	entry, err := mgr.CreateWithSummary(st, "manual", "Manual backup", true, 10)
	if err != nil {
		t.Fatalf("CreateWithSummary: %v", err)
	}
	bakRaw, err := os.ReadFile(filepath.Join(mgr.Dir, entry.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bakRaw), secretVal) {
		t.Fatalf("local backup file leaked plaintext API key!")
	}
	if !strings.Contains(string(bakRaw), `"encrypted_secrets"`) {
		t.Fatalf("expected encrypted_secrets envelope in local backup")
	}

	// Mutate secret, then restore local backup -> original secret recovered.
	if err := st.SetSecret(ref, "sk-mutated-value"); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Restore(st, entry.ID); err != nil {
		t.Fatalf("Restore local encrypted backup: %v", err)
	}
	got, err := st.GetSecret(ref)
	if err != nil || got != secretVal {
		t.Fatalf("expected restored secret %q, got %q err=%v", secretVal, got, err)
	}

	// 2. Password-encrypted export MUST NOT contain plaintext API key or export password.
	const exportPW = "export-bundle-pass-456"
	encBytes, err := mgr.ExportEncrypted(st, true, exportPW)
	if err != nil {
		t.Fatalf("ExportEncrypted: %v", err)
	}
	if strings.Contains(string(encBytes), secretVal) || strings.Contains(string(encBytes), exportPW) {
		t.Fatalf("encrypted export leaked plaintext!")
	}

	// Importing into a fresh vault with a DIFFERENT master password:
	dir2 := t.TempDir()
	st2 := &store.Store{Dir: dir2, BackupDir: dir2}
	if err := st2.SetupVault("other-machine-master-pw"); err != nil {
		t.Fatal(err)
	}
	mgr2 := NewAppManager(st2.BackupBaseDir())

	if _, err := mgr2.ImportWithOptions(st2, encBytes, RestoreOptions{Scope: RestoreScopeAll}); !errors.Is(err, ErrBackupPasswordRequired) {
		t.Fatalf("expected ErrBackupPasswordRequired, got %v", err)
	}
	if _, err := mgr2.ImportWithOptions(st2, encBytes, RestoreOptions{Scope: RestoreScopeAll, DecryptPassword: "wrong-export-pw"}); !errors.Is(err, store.ErrInvalidMasterPassword) {
		t.Fatalf("expected ErrInvalidMasterPassword, got %v", err)
	}
	if _, err := mgr2.ImportWithOptions(st2, encBytes, RestoreOptions{Scope: RestoreScopeAll, DecryptPassword: exportPW}); err != nil {
		t.Fatalf("ImportWithOptions encrypted: %v", err)
	}
	got2, err := st2.GetSecret(ref)
	if err != nil || got2 != secretVal {
		t.Fatalf("expected decrypted imported secret %q, got %q err=%v", secretVal, got2, err)
	}
	// Verify target machine's secrets.json is still encrypted (no plaintext on disk).
	rawSec2, err := os.ReadFile(filepath.Join(dir2, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawSec2), secretVal) {
		t.Fatalf("target secrets.json leaked plaintext!")
	}
}

func TestChangeMasterPasswordRewrapsHistoricalBackups(t *testing.T) {
	EnableSaveHook()

	dir := t.TempDir()
	st := &store.Store{Dir: dir}
	const oldPW = "old-master-password-1"
	const newPW = "new-master-password-2"
	if err := st.SetupVault(oldPW); err != nil {
		t.Fatalf("SetupVault: %v", err)
	}

	d := &store.Data{Version: 1, GatewayPort: 4100}
	_ = d.AddProvider("acme", "https://api.acme.test")
	ref1, _ := d.AddKey("acme", "k1", "default", "sk-historical-key-1111")
	if err := st.SetSecret(ref1, "sk-historical-key-1111"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveWithoutHook(d); err != nil {
		t.Fatal(err)
	}

	mgr := NewAppManager(st.BackupBaseDir())
	entry, err := mgr.CreateWithSummary(st, "manual", "Before deletion", true, 10)
	if err != nil {
		t.Fatalf("CreateWithSummary: %v", err)
	}
	bakPath := filepath.Join(mgr.Dir, entry.ID+".json")
	beforeBytes, err := os.ReadFile(bakPath)
	if err != nil {
		t.Fatal(err)
	}

	// Delete key1 from active store, then change master password.
	_, _ = d.RemoveKey("acme", "k1")
	_ = st.DeleteSecret(ref1)
	_ = st.SaveWithoutHook(d)

	if err := st.ChangeMasterPassword(oldPW, newPW); err != nil {
		t.Fatalf("ChangeMasterPassword: %v", err)
	}

	afterBytes, err := os.ReadFile(bakPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeBytes) == string(afterBytes) {
		t.Fatalf("expected historical backup envelope to be re-wrapped after master password change")
	}

	// Restoring the historical backup into a fresh store must ONLY unlock with newPW, not oldPW,
	// and must still preserve the historically deleted key1 secret.
	restoreDir := t.TempDir()
	st2 := &store.Store{Dir: restoreDir}
	mgr2 := NewAppManager(st2.BackupBaseDir())
	if _, err := mgr2.ImportWithOptions(st2, afterBytes, RestoreOptions{Scope: RestoreScopeAll}); err != nil {
		t.Fatalf("ImportWithOptions: %v", err)
	}
	if err := st2.UnlockVault(oldPW); !errors.Is(err, store.ErrInvalidMasterPassword) {
		t.Fatalf("old master password should no longer unlock historical backup, got %v", err)
	}
	if err := st2.UnlockVault(newPW); err != nil {
		t.Fatalf("new master password should unlock historical backup: %v", err)
	}
	got, err := st2.GetSecret(ref1)
	if err != nil || got != "sk-historical-key-1111" {
		t.Fatalf("expected historical secret preserved after rewrap, got %q err=%v", got, err)
	}
}


