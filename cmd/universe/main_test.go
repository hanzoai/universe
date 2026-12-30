package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "../.."))
}

func TestRepoCheckPasses(t *testing.T) {
	if err := runCheck(repoRoot(t)); err != nil {
		t.Fatalf("runCheck failed on repo: %v", err)
	}
}

func TestRenderAllProfiles(t *testing.T) {
	root := repoRoot(t)
	profiles := []string{"local", "sovereign", "ha", "distributed", "mining", "proving", "validator", "reseller"}
	for _, p := range profiles {
		out, err := runRender(root, []string{p})
		if err != nil {
			t.Fatalf("render %s: %v", p, err)
		}
		if !strings.Contains(out, "services:") {
			t.Fatalf("render %s missing services block", p)
		}
	}
	composed, err := runRender(root, []string{"ha", "distributed", "mining", "proving", "validator", "reseller"})
	if err != nil {
		t.Fatalf("render composed: %v", err)
	}
	if !strings.Contains(composed, "ghcr.io/hanzoai/edge") {
		t.Fatalf("composed render missing pluggable edge image")
	}
}

func TestCheckRejectsInvalidStates(t *testing.T) {
	base := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		mustWrite(t, filepath.Join(dir, "releases.yaml"), `releases:
  hanzod:
    repo: ghcr.io/hanzoai/node
    tag: "v0.2.5"
    digest: sha256:e5d1ee0c01e21b7dadfb18333490c949fcf0b5e0e198ba5bbb32dd1dfa3d6368
    source: github.com/hanzoai/node
  luxd:
    repo: ghcr.io/luxfi/node
    tag: "1.37.9"
    digest: sha256:66d420cf74de5a2bc54741ea3f26280c25505794dde08c18d87203312aaa6adb
    source: github.com/luxfi/node
  zood:
    repo: ghcr.io/zooai/node
    tag: "v0.1.6"
    digest: sha256:d54fd44a998c7e9ba4cd17be68ebbb4c4abdbe93ff66626f249a36980c7c6766
    source: github.com/zooai/node
`)
		mustWrite(t, filepath.Join(dir, "services.yaml"), `services:
  hanzod:
    release: hanzod
    kind: StatefulSet
    binary: /usr/local/bin/hanzod
    ports: [{ name: http, port: 3690 }]
    healthz: /healthz
  luxd:
    release: luxd
    kind: StatefulSet
    binary: /usr/local/bin/luxd
    ports: [{ name: http, port: 9630 }]
    healthz: /v1/health
  zood:
    release: zood
    kind: StatefulSet
    binary: /usr/local/bin/zood
    ports: [{ name: http, port: 9630 }]
    healthz: /v1/health
`)
		mustWrite(t, filepath.Join(dir, "networks.yaml"), `networks:
  lux:
    mainnet: { networkId: 1, chainId: 96369, client: luxd, rpcUrl: https://api.lux.network/v1/bc/C/rpc }
    testnet: { networkId: 2, chainId: 96368, client: luxd, rpcUrl: https://api.lux.network/testnet/v1/bc/C/rpc }
    devnet:  { networkId: 3, chainId: 96367, client: luxd, rpcUrl: https://api.lux-dev.network/v1/bc/C/rpc }
  hanzo:
    mainnet: { networkId: 1, chainId: 36963, client: hanzod, rpcUrl: https://api.hanzo.network/v1/bc/C/rpc }
    testnet: { networkId: 2, chainId: 36962, client: hanzod, rpcUrl: https://api.hanzo-test.network/v1/bc/C/rpc }
    devnet:  { networkId: 3, chainId: 36964, client: hanzod, rpcUrl: https://api.hanzo-dev.network/v1/bc/C/rpc }
  zoo:
    mainnet: { networkId: 1, chainId: 200200, client: zood, rpcUrl: https://api.zoo.network/v1/bc/C/rpc }
    testnet: { networkId: 2, chainId: 200201, client: zood, rpcUrl: https://api.zoo-test.network/v1/bc/C/rpc }
    devnet:  { networkId: 3, chainId: 200202, client: zood, rpcUrl: https://api.zoo-dev.network/v1/bc/C/rpc }
`)
		mustWrite(t, filepath.Join(dir, "profiles", "base.yaml"), `profile: base
namespace: hanzo
services:
  hanzod: { replicas: 1 }
  luxd: { replicas: 1 }
  zood: { replicas: 1 }
`)
		if err := runCheck(dir); err != nil {
			t.Fatalf("baseline fixture failed: %v", err)
		}
		return dir
	}

	t.Run("forbidden image key in profile", func(t *testing.T) {
		dir := base(t)
		mustWrite(t, filepath.Join(dir, "profiles", "base.yaml"), `profile: base
namespace: hanzo
services:
  hanzod:
    replicas: 1
    image: { repository: ghcr.io/hanzoai/node, tag: "v0.2.5" }
  luxd: { replicas: 1 }
  zood: { replicas: 1 }
`)
		if err := runCheck(dir); err == nil || !strings.Contains(err.Error(), "forbidden key") {
			t.Fatalf("expected forbidden key error, got: %v", err)
		}
	})

	t.Run("empty digest rejected", func(t *testing.T) {
		dir := base(t)
		b, _ := os.ReadFile(filepath.Join(dir, "releases.yaml"))
		s := strings.Replace(string(b), "sha256:e5d1ee0c01e21b7dadfb18333490c949fcf0b5e0e198ba5bbb32dd1dfa3d6368", `""`, 1)
		mustWrite(t, filepath.Join(dir, "releases.yaml"), s)
		if err := runCheck(dir); err == nil || !strings.Contains(err.Error(), "digest") {
			t.Fatalf("expected digest error, got: %v", err)
		}
	})

	t.Run("duplicate chainId rejected", func(t *testing.T) {
		dir := base(t)
		b, _ := os.ReadFile(filepath.Join(dir, "networks.yaml"))
		s := strings.Replace(string(b), "96368", "96369", 1)
		mustWrite(t, filepath.Join(dir, "networks.yaml"), s)
		if err := runCheck(dir); err == nil || !strings.Contains(err.Error(), "duplicate chainId") {
			t.Fatalf("expected duplicate chainId error, got: %v", err)
		}
	})

	t.Run("orphaned release rejected", func(t *testing.T) {
		dir := base(t)
		b, _ := os.ReadFile(filepath.Join(dir, "releases.yaml"))
		mustWrite(t, filepath.Join(dir, "releases.yaml"), string(b)+`  unused:
    sourceOnly: true
    source: github.com/hanzoai/unused
`)
		if err := runCheck(dir); err == nil || !strings.Contains(err.Error(), "orphaned release") {
			t.Fatalf("expected orphaned release error, got: %v", err)
		}
	})

	daemonSet := func(t *testing.T, hanzod string) string {
		t.Helper()
		dir := base(t)
		b, _ := os.ReadFile(filepath.Join(dir, "services.yaml"))
		mustWrite(t, filepath.Join(dir, "services.yaml"), strings.Replace(string(b), "kind: StatefulSet", "kind: DaemonSet", 1))
		mustWrite(t, filepath.Join(dir, "profiles", "base.yaml"), `profile: base
namespace: hanzo
services:
`+hanzod+`  luxd: { replicas: 1 }
  zood: { replicas: 1 }
`)
		return dir
	}

	t.Run("daemonset runs one per machine without replicas", func(t *testing.T) {
		dir := daemonSet(t, "  hanzod:\n    persistence: { enabled: true, mountPath: /data, hostPath: /var/lib/hanzod }\n")
		if err := runCheck(dir); err != nil {
			t.Fatalf("expected DaemonSet without replicas to pass, got: %v", err)
		}
		out, err := runRender(dir, []string{"base"})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "kind: DaemonSet") || !strings.Contains(out, "hostPath: /var/lib/hanzod") {
			t.Fatalf("render lost the DaemonSet or its hostPath:\n%s", out)
		}
	})

	t.Run("daemonset rejects replicas", func(t *testing.T) {
		dir := daemonSet(t, "  hanzod: { replicas: 2 }\n")
		if err := runCheck(dir); err == nil || !strings.Contains(err.Error(), "one per machine") {
			t.Fatalf("expected one-per-machine error, got: %v", err)
		}
	})

	t.Run("daemonset persistence needs a hostPath", func(t *testing.T) {
		dir := daemonSet(t, "  hanzod:\n    persistence: { enabled: true, mountPath: /data, size: 10Gi }\n")
		if err := runCheck(dir); err == nil || !strings.Contains(err.Error(), "absolute hostPath") {
			t.Fatalf("expected hostPath error, got: %v", err)
		}
	})
}

func TestNetwork(t *testing.T) {
	root := repoRoot(t)
	ids, err := runNetwork(root, "devnet", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"lux ", "hanzo ", "zoo ", "networkId 3", "chainId 36964"} {
		if !strings.Contains(ids, want) {
			t.Fatalf("devnet output lacks %q:\n%s", want, ids)
		}
	}
	if strings.Contains(ids, "https://") {
		t.Fatalf("ids only must not name endpoints:\n%s", ids)
	}
	full, err := runNetwork(root, "devnet", func(string) string { return "probed" })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(full, "client hanzod") || !strings.Contains(full, "probed") {
		t.Fatalf("detail lacks client or probe:\n%s", full)
	}
	if _, err := runNetwork(root, "local", nil); err == nil {
		t.Fatal("expected an unknown network to fail")
	}
}

// The machine runs exactly one hanzod, with no engine, router or Kai service beside it.
func TestOneHanzodPerMachine(t *testing.T) {
	root := repoRoot(t)
	u, err := loadUniverse(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Services["hanzod"].Kind; got != "DaemonSet" {
		t.Fatalf("hanzod kind = %q, want DaemonSet", got)
	}
	for _, gone := range []string{"engine", "zen-router", "kai"} {
		if _, ok := u.Services[gone]; ok {
			t.Fatalf("services.%s still declared; only hanzod runs on the machine", gone)
		}
		if _, ok := u.Releases[gone]; ok {
			t.Fatalf("releases.%s still declared; only hanzod runs on the machine", gone)
		}
	}
}

// Regression test for issue #10: managed clone checkout/re-stamp, cache reuse,
// missing tag, dirty clone, explicit HANZO_CLOUD_DIR override, and running-revision mismatch.
func TestLocalLauncherPinTracking(t *testing.T) {
	tmp := t.TempDir()
	work := filepath.Join(tmp, "work")
	bare := filepath.Join(tmp, "cloud.git")
	repo := filepath.Join(tmp, "universe")
	state := filepath.Join(tmp, "state")

	// Copy real scripts/local.sh into temp universe root.
	localShBytes, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", "local.sh"))
	if err != nil {
		t.Fatal(err)
	}
	localSh := filepath.Join(repo, "scripts", "local.sh")
	mustWrite(t, localSh, string(localShBytes))
	if err := os.Chmod(localSh, 0o755); err != nil {
		t.Fatal(err)
	}

	writePin := func(tag string) {
		mustWrite(t, filepath.Join(repo, "releases.yaml"), fmt.Sprintf("releases:\n  cloud:\n    repo: ghcr.io/hanzoai/cloud\n    tag: %q\n    digest: sha256:ea418959784a7924dda2d89789b51bcb820efe15a5374c0c610065e5bab74e6e\n    source: github.com/hanzoai/cloud\n", tag))
	}

	// Build a bare git repo with two tagged revisions: v1.0.0 and v2.0.0.
	runGit(t, tmp, "init", "--bare", bare)
	runGit(t, tmp, "init", work)
	runGit(t, work, "config", "user.email", "test@hanzo.ai")
	runGit(t, work, "config", "user.name", "Test")
	runGit(t, work, "remote", "add", "origin", bare)

	writeFakeCloud := func(ver string) {
		mustWrite(t, filepath.Join(work, "go.mod"), "module example.com/fakecloud\n\ngo 1.25\n")
		mustWrite(t, filepath.Join(work, "cmd", "cloud", "main.go"), fmt.Sprintf(`package main
import (
	"flag"
	"fmt"
	"net/http"
	"os"
)
func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Print(%q)
		return
	}
	listen := flag.String("listen", "127.0.0.1:0", "")
	_ = flag.String("data-dir", "", "")
	_ = flag.String("domain", "", "")
	_ = flag.String("iam-issuer", "", "")
	flag.Parse()
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, %q) })
	_ = http.ListenAndServe(*listen, mux)
}
`, ver, ver))
		mustWrite(t, filepath.Join(work, "cmd", "fleet", "main.go"), `package main
import (
	"flag"
	"os"
)
func main() {
	out := flag.String("o", "bin/apps", "")
	_ = flag.String("group", "", "")
	_ = flag.String("exclude", "", "")
	_ = flag.String("apps", "", "")
	_ = flag.String("tags", "", "")
	_ = flag.String("ldflags", "", "")
	_ = flag.String("links", "", "")
	flag.Parse()
	_ = os.WriteFile(*out, []byte("#!/bin/sh\necho apps\n"), 0o755)
}
`)
	}

	writeFakeCloud("v1.0.0")
	runGit(t, work, "add", ".")
	runGit(t, work, "commit", "-m", "v1.0.0")
	runGit(t, work, "tag", "v1.0.0")
	shaA := strings.TrimSpace(runGit(t, work, "rev-parse", "HEAD"))

	writeFakeCloud("v2.0.0")
	runGit(t, work, "add", ".")
	runGit(t, work, "commit", "-m", "v2.0.0")
	runGit(t, work, "tag", "v2.0.0")
	shaB := strings.TrimSpace(runGit(t, work, "rev-parse", "HEAD"))
	runGit(t, work, "push", "origin", "HEAD", "--tags")

	runLocal := func(extraEnv []string, args ...string) (string, error) {
		cmd := exec.Command(localSh, args...)
		cmd.Env = append(os.Environ(),
			"HANZO_DIR="+state,
			"CLOUD_REPO=file://"+bare,
			"GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_CONFIG_SYSTEM=/dev/null",
		)
		cmd.Env = append(cmd.Env, extraEnv...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// 1. Build tag A (1.0.0).
	writePin("1.0.0")
	if out, err := runLocal(nil, "build"); err != nil {
		t.Fatalf("build 1.0.0 failed: %v\n%s", err, out)
	}
	cloudBin := filepath.Join(state, "cloud", "bin", "cloud")
	stampPath := filepath.Join(state, "cloud", "bin", ".built")
	if got := runBin(t, cloudBin, "--version"); got != "v1.0.0" {
		t.Fatalf("got binary version %q, want v1.0.0", got)
	}
	stampA := readStr(t, stampPath)
	wantStampA := fmt.Sprintf("mode=pinned tag=1.0.0 sha=%s apps=all", shaA)
	if stampA != wantStampA {
		t.Fatalf("stamp A = %q, want %q", stampA, wantStampA)
	}

	// 2. Unchanged pin -> cache reuse (mtime unchanged).
	infoBefore, err := os.Stat(cloudBin)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if out, err := runLocal(nil, "build"); err != nil {
		t.Fatalf("cached build failed: %v\n%s", err, out)
	}
	infoAfter, err := os.Stat(cloudBin)
	if err != nil {
		t.Fatal(err)
	}
	if !infoAfter.ModTime().Equal(infoBefore.ModTime()) {
		t.Fatalf("expected cache reuse (unchanged mtime), but binary was rebuilt")
	}

	// 3. Advance lock to B (2.0.0) on reused managed clone -> rebuilds actual B.
	writePin("2.0.0")
	if out, err := runLocal(nil, "build"); err != nil {
		t.Fatalf("build 2.0.0 failed: %v\n%s", err, out)
	}
	if got := runBin(t, cloudBin, "--version"); got != "v2.0.0" {
		t.Fatalf("got binary version %q, want v2.0.0", got)
	}
	stampB := readStr(t, stampPath)
	wantStampB := fmt.Sprintf("mode=pinned tag=2.0.0 sha=%s apps=all", shaB)
	if stampB != wantStampB {
		t.Fatalf("stamp B = %q, want %q", stampB, wantStampB)
	}

	// 4. Missing tag fails clearly and does NOT relabel stamp.
	writePin("9.9.9")
	if out, err := runLocal(nil, "build"); err == nil {
		t.Fatalf("expected missing tag 9.9.9 to fail, got success:\n%s", out)
	}
	if got := readStr(t, stampPath); got != wantStampB {
		t.Fatalf("stamp mutated on missing tag: got %q, want %q", got, wantStampB)
	}

	// 5. Dirty managed clone fails clearly without resetting or stamping.
	writePin("1.0.0")
	dirtyFile := filepath.Join(state, "cloud", "UNTRACKED.txt")
	mustWrite(t, dirtyFile, "keep me")
	if out, err := runLocal(nil, "build"); err == nil || !strings.Contains(out, "dirty") {
		t.Fatalf("expected dirty managed checkout error, got err=%v out=%s", err, out)
	}
	if _, err := os.Stat(dirtyFile); err != nil {
		t.Fatalf("dirty file was removed unexpectedly: %v", err)
	}
	_ = os.Remove(dirtyFile)

	// 6. Explicit HANZO_CLOUD_DIR override stays untouched and is NOT certified as pinned.
	overrideDir := filepath.Join(tmp, "dev-override")
	runGit(t, tmp, "clone", "--quiet", bare, overrideDir)
	runGit(t, overrideDir, "checkout", "--quiet", "v1.0.0")
	mustWrite(t, filepath.Join(overrideDir, "DEV_NOTE.txt"), "wip")
	writePin("2.0.0")
	if out, err := runLocal([]string{"HANZO_CLOUD_DIR=" + overrideDir}, "build"); err != nil {
		t.Fatalf("override build failed: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(runGit(t, overrideDir, "rev-parse", "HEAD")); got != shaA {
		t.Fatalf("override checkout HEAD was mutated: got %s, want %s", got, shaA)
	}
	overrideStamp := readStr(t, filepath.Join(overrideDir, "bin", ".built"))
	if !strings.HasPrefix(overrideStamp, "mode=override ") || strings.Contains(overrideStamp, "mode=pinned") {
		t.Fatalf("override stamp must be mode=override, got %q", overrideStamp)
	}

	// 7. Running cloud from older revision reports mismatch without silently restarting it.
	port := freePortBlock(t)
	writePin("1.0.0")
	portEnv := []string{fmt.Sprintf("PORT=%d", port), "HANZOD_PORT=1", "APP_PORT=1", "TIMEOUT=15"}
	if out, err := runLocal(portEnv, "up"); err != nil {
		t.Fatalf("up 1.0.0 failed: %v\n%s", err, out)
	}
	t.Cleanup(func() { _, _ = runLocal(portEnv, "down") })
	pidBefore := readStr(t, filepath.Join(state, "run", "cloud.pid"))

	writePin("2.0.0")
	out, err := runLocal(portEnv, "up")
	if err != nil {
		t.Fatalf("up while running older revision failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "different revision") || !strings.Contains(out, "not restarting") {
		t.Fatalf("expected revision mismatch warning without restart, got:\n%s", out)
	}
	pidAfter := readStr(t, filepath.Join(state, "run", "cloud.pid"))
	if pidAfter != pidBefore {
		t.Fatalf("cloud PID changed from %s to %s (must not silently restart)", pidBefore, pidAfter)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readStr(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return string(out)
}

func runBin(t *testing.T, bin string, args ...string) string {
	t.Helper()
	out, err := exec.Command(bin, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v failed: %v\n%s", bin, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func freePortBlock(t *testing.T) int {
	t.Helper()
	for base := 18100; base < 19000; base += 10 {
		ok := true
		var lns []net.Listener
		for p := base; p < base+7; p++ {
			ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
			if err != nil {
				ok = false
				break
			}
			lns = append(lns, ln)
		}
		for _, ln := range lns {
			_ = ln.Close()
		}
		if ok {
			return base
		}
	}
	t.Fatal("no free 7-port block found")
	return 0
}
