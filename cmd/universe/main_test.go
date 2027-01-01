package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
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

func TestNativeTools(t *testing.T) {
	root := repoRoot(t)
	for _, path := range []string{"hanzo.yml", "charts/service/Chart.yaml", "charts/service/values.yaml"} {
		var doc map[string]any
		if err := loadYAML(filepath.Join(root, path), &doc); err != nil || len(doc) == 0 {
			t.Fatalf("%s: expected a YAML mapping, got %v", path, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(root, "e2e/package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Dependencies    map[string]string
		DevDependencies map[string]string
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		t.Fatal(err)
	}
	if pkg.DevDependencies["@hanzo/browser"] == "" {
		t.Fatal("missing @hanzo/browser")
	}
	for _, deps := range []map[string]string{pkg.Dependencies, pkg.DevDependencies} {
		for name := range deps {
			for _, other := range []string{"playwright", "puppeteer", "vitest", "esbuild", "webpack"} {
				if strings.Contains(strings.ToLower(name), other) {
					t.Errorf("unexpected e2e dependency %s", name)
				}
			}
		}
	}
}

func TestRenderAllProfiles(t *testing.T) {
	root := repoRoot(t)
	helm := func(t *testing.T, values string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "helm", args...)
		cmd.Dir = root
		cmd.Stdin = strings.NewReader(values)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("helm %v: %v\n%s%s", args, err, stderr.String(), out)
		}
		return out
	}
	helm(t, "", "lint", "charts/service")
	files, err := filepath.Glob(filepath.Join(root, "profiles", "*.yaml"))
	if err != nil || len(files) < 8 {
		t.Fatalf("profiles: expected at least eight, got %d (%v)", len(files), err)
	}
	check := func(name string, profiles []string) {
		t.Run(name, func(t *testing.T) {
			values, err := runRender(root, profiles)
			if err != nil {
				t.Fatal(err)
			}
			var spec struct {
				Services map[string]struct {
					Enabled    *bool
					SourceOnly bool `yaml:"sourceOnly"`
				}
			}
			if err := yaml.Unmarshal([]byte(values), &spec); err != nil || len(spec.Services) == 0 {
				t.Fatalf("missing rendered services: %v", err)
			}
			for _, target := range []string{"all", "kubernetes", "native"} {
				out := helm(t, values, "template", name, "charts/service", "-f", "-", "--set", "renderTarget="+target)
				if name == "composed" && target == "all" {
					for _, want := range []string{
						"ghcr.io/hanzoai/edge",
						"terminationGracePeriodSeconds: 60",
						"sleep 15",
						"maxUnavailable: 0",
						"minAvailable: 2",
						"pg_isready",
						"runAsNonRoot: true",
						"runAsUser: 1000",
						"allowPrivilegeEscalation: false",
						"privileged: false",
						"User=hanzo",
						"Group=hanzo",
						"NoNewPrivileges=true",
					} {
						if !bytes.Contains(out, []byte(want)) {
							t.Fatalf("composed chart missing %q", want)
						}
					}
					for _, forbid := range []string{
						"runAsUser: 0",
						"User=root",
						"ExecStartPre=+",
						"privileged: true",
					} {
						if bytes.Contains(out, []byte(forbid)) {
							t.Fatalf("composed chart must not contain %q", forbid)
						}
					}
				}
				workloads := make(map[string]bool)
				native := make(map[string]bool)
				dec := yaml.NewDecoder(bytes.NewReader(out))
				for {
					var doc struct {
						Kind     string
						Metadata struct {
							Name   string
							Labels map[string]string
						}
					}
					if err := dec.Decode(&doc); err == io.EOF {
						break
					} else if err != nil {
						t.Fatalf("%s: %v", target, err)
					}
					label := doc.Metadata.Labels["hanzo.ai/target"]
					switch {
					case doc.Kind == "ConfigMap" && (label == "native-systemd" || label == "native-compose"):
						native[label] = true
					case target == "native":
						t.Fatalf("unexpected %s %q in native output", doc.Kind, doc.Metadata.Name)
					case doc.Kind == "Deployment" || doc.Kind == "StatefulSet" || doc.Kind == "DaemonSet":
						workloads[doc.Metadata.Name] = true
					}
				}
				if target == "kubernetes" && len(native) != 0 || target != "kubernetes" && len(native) != 2 {
					t.Errorf("%s: unexpected native outputs %v", target, native)
				}
				for svc, cfg := range spec.Services {
					want := target != "native" && !cfg.SourceOnly && (cfg.Enabled == nil || *cfg.Enabled)
					if workloads[svc] != want {
						t.Errorf("%s: workload %s present=%t, want %t", target, svc, workloads[svc], want)
					}
				}
			}
		})
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		check(name, []string{name})
	}
	check("composed", []string{"ha", "distributed", "mining", "proving", "validator", "reseller"})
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
    mainnet: { networkId: 1, chainId: 96369, client: luxd, rpcUrl: https://api.lux.network/v1/chain/c/rpc }
    testnet: { networkId: 2, chainId: 96368, client: luxd, rpcUrl: https://api.lux.network/testnet/v1/chain/c/rpc }
    devnet:  { networkId: 3, chainId: 96367, client: luxd, rpcUrl: https://api.lux-dev.network/v1/chain/c/rpc }
  hanzo:
    mainnet: { networkId: 1, chainId: 36963, client: hanzod, rpcUrl: https://api.hanzo.network/v1/chain/hanzo/rpc }
    testnet: { networkId: 2, chainId: 36962, client: hanzod, rpcUrl: https://api.hanzo-test.network/v1/chain/hanzo/rpc }
    devnet:  { networkId: 3, chainId: 36964, client: hanzod, rpcUrl: https://api.hanzo-dev.network/v1/chain/hanzo/rpc }
  zoo:
    mainnet: { networkId: 1, chainId: 200200, client: zood, rpcUrl: https://api.zoo.network/v1/chain/zoo/rpc }
    testnet: { networkId: 2, chainId: 200201, client: zood, rpcUrl: https://api.zoo-test.network/v1/chain/zoo/rpc }
    devnet:  { networkId: 3, chainId: 200202, client: zood, rpcUrl: https://api.zoo-dev.network/v1/chain/zoo/rpc }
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

// The forge token goes to our helper only, and each way of failing has its own words.
func TestModuleAccess(t *testing.T) {
	var status atomic.Int32
	forge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The forge's words when it cannot reach IAM to verify a token.
		if status.Load() == -1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
			// git does not show this body, so only asking again reads it.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, "invalid Hanzo IAM token: unavailable\n")
			return
		}
		if code := int(status.Load()); code != 0 {
			w.WriteHeader(code)
			return
		}
		if _, _, ok := r.BasicAuth(); !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="forge"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/info/refs"):
			fmt.Fprint(w, strings.Repeat("a", 40)+"\trefs/heads/main\n")
		case strings.HasSuffix(r.URL.Path, "/HEAD"):
			fmt.Fprint(w, "ref: refs/heads/main\n")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer forge.Close()

	tmp := t.TempDir()
	stored := filepath.Join(tmp, "stored")
	mustWrite(t, filepath.Join(tmp, "gitconfig"), fmt.Sprintf("[credential]\n\thelper = \"!f() { cat >>'%s'; }; f\"\n", stored))
	bin := filepath.Join(tmp, "bin")
	stub := func(name, body string) {
		mustWrite(t, filepath.Join(bin, name), "#!/bin/sh\n"+body+"\n")
		if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stub("sleep", "exit 0")
	signedIn := `[ "$2" = git-credential ] && [ "$3" = get ] && printf 'username=u\npassword=forge-token\n'; exit 0`
	stub("hanzo", signedIn)
	var job []string

	access := func() (string, error) {
		cmd := exec.Command(filepath.Join(repoRoot(t), "scripts", "local.sh"), "access")
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "HOME="+tmp, "FORGE="+forge.URL,
			"GIT_CONFIG_GLOBAL="+filepath.Join(tmp, "gitconfig"), "GIT_CONFIG_SYSTEM=/dev/null",
			"NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1", "GITHUB_ACTIONS=")
		cmd.Env = append(cmd.Env, job...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// In a CI job the host's sign-in is not asked, with or without the job's token.
	stub("hanzo", `echo called >>'`+filepath.Join(tmp, "host")+`'; exit 0`)
	job = []string{"GITHUB_ACTIONS=true", "CLOUD_MODULE_TOKEN="}
	if out, err := access(); err == nil || !strings.Contains(out, "[refused]") {
		t.Fatalf("a job without its credential: err=%v\n%s", err, out)
	}
	job = []string{"GITHUB_ACTIONS=true", "CLOUD_MODULE_TOKEN=job-token"}
	if out, err := access(); err != nil {
		t.Fatalf("a job with its credential: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(tmp, "host")); err == nil {
		t.Fatal("the host's sign-in was used in a CI job")
	}
	job = nil
	stub("hanzo", signedIn)

	if out, err := access(); err != nil || !strings.Contains(out, "read access to all 14") {
		t.Fatalf("access: err=%v\n%s", err, out)
	}
	if b, err := os.ReadFile(stored); err == nil {
		t.Fatalf("another credential helper was handed the forge token:\n%s", b)
	}
	for code, want := range map[int32]string{403: "[refused]", 401: "[refused]", 502: "[forge]", 503: "[forge]", -1: "[forge]"} {
		status.Store(code)
		out, err := access()
		if err == nil || !strings.Contains(out, want) {
			t.Fatalf("status %d: err=%v, want %q in\n%s", code, err, want, out)
		}
		if (code >= 500 || code == -1) && !strings.Contains(out, "retry 5 of 5") {
			t.Fatalf("status %d was not retried five times:\n%s", code, out)
		}
	}
	// What the CLI prints when whoami fails.
	const login = " \\`hanzo auth login\\`"
	for said, want := range map[string]string{
		"Error: not signed in to hanzo — run" + login:                                            "not signed in: run",
		"Error: signed out — sign in" + login:                                                    "not signed in: run",
		"Error: userinfo failed (401 Unauthorized): session may be expired — run" + login:        "not signed in: run",
		"Error: userinfo failed (503 Service Unavailable): session may be expired — run" + login: "could not check your sign-in",
		"Error: calling IAM userinfo":                                                            "could not check your sign-in",
	} {
		stub("hanzo", "echo \""+said+"\" >&2; exit 1")
		if out, err := access(); err == nil || !strings.Contains(out, "[sign-in] "+want) {
			t.Fatalf("whoami said %q: err=%v, want %q in\n%s", said, err, want, out)
		}
	}
}

// The machine runs exactly one hanzod, with no engine, router or Kai service beside it.
func TestOneHanzodPerMachine(t *testing.T) {
	root := repoRoot(t)
	u, err := loadUniverse(root)
	if err != nil {
		t.Fatal(err)
	}
	hd := u.Services["hanzod"]
	if got := hd.Kind; got != "DaemonSet" {
		t.Fatalf("hanzod kind = %q, want DaemonSet", got)
	}
	if hd.ZapPort != 9999 {
		t.Fatalf("hanzod zapPort = %d, want 9999", hd.ZapPort)
	}
	for _, p := range hd.Ports {
		if p.Port == 2379 || p.Port == 9182 {
			t.Fatalf("hanzod still declares legacy port %d", p.Port)
		}
		if p.Port == hd.ZapPort {
			t.Fatalf("hanzod port %q duplicates zapPort %d", p.Name, hd.ZapPort)
		}
	}
	for name, svc := range u.Services {
		for _, suffix := range []string{"-node", "-headless", "-ha", "-svc", "-pdb"} {
			if strings.HasSuffix(name, suffix) {
				t.Fatalf("services.%s violates flat single-word naming (%s)", name, suffix)
			}
		}
		if strings.HasPrefix(svc.Healthz, "tcp:") {
			t.Fatalf("services.%s uses blind tcp probe %q; require real HTTP or exec probe", name, svc.Healthz)
		}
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
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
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

	// The launcher reads the pin with the repository's own tool.
	for _, f := range []string{"go.mod", "go.sum", "cmd/universe/main.go"} {
		b, err := os.ReadFile(filepath.Join(repoRoot(t), f))
		if err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(repo, f), string(b))
	}

	commits := map[string]string{}
	writePin := func(tag string) {
		mustWrite(t, filepath.Join(repo, "releases.yaml"), fmt.Sprintf("releases:\n  cloud:\n    repo: ghcr.io/hanzoai/cloud\n    tag: %q\n    commit: %q\n    digest: sha256:ea418959784a7924dda2d89789b51bcb820efe15a5374c0c610065e5bab74e6e\n    source: github.com/hanzoai/cloud\n", tag, commits[tag]))
	}

	// Build a bare git repo with two tagged revisions: v1.0.0 and v2.0.0.
	runGit(t, tmp, "init", "--bare", bare)
	runGit(t, tmp, "init", work)
	runGit(t, work, "config", "user.email", "test@hanzo.ai")
	runGit(t, work, "config", "user.name", "Test")
	runGit(t, work, "remote", "add", "origin", bare)

	writeFakeCloud := func(ver string) {
		// One private module, served from the tree, so that fetching it can fail.
		mustWrite(t, filepath.Join(work, "go.mod"), "module example.com/fakecloud\n\ngo 1.25\n\nrequire github.com/luxfi/kms v1.0.0\n\nreplace github.com/luxfi/kms => ./kms\n")
		mustWrite(t, filepath.Join(work, "kms", "go.mod"), "module github.com/luxfi/kms\n\ngo 1.25\n")
		mustWrite(t, filepath.Join(work, "plugin", "ping", "main.go"), "package main\n\nfunc main() {}\n")
		mustWrite(t, filepath.Join(work, "manifest", "apps.go"), "package manifest\n")
		mustWrite(t, filepath.Join(work, "cmd", "cloud", "main.go"), fmt.Sprintf(`package main
import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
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
	// As the real cloud: a sandbox network refuses production payment settings.
	if n := os.Getenv("CLOUD_NETWORK"); (n == "devnet" || n == "testnet") &&
		(os.Getenv("KUBECONFIG") != "/dev/null" || os.Getenv("CLOUD_PUBSUB_HOST") != "127.0.0.1" || os.Getenv("SQUARE_ENVIRONMENT") != "sandbox" || os.Getenv("SQUARE_ACCESS_TOKEN") != "") {
		fmt.Fprintln(os.Stderr, "sandbox money: refused")
		os.Exit(1)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/env", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, strings.Join(os.Environ(), "\n")) })
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, %q) })
	// An app process: in the host's group and folder, and outliving a killed host.
	// One of them elsewhere than the data folder.
	for file, dir := range map[string]string{"app.pid": "", "elsewhere.pid": "/"} {
		app := exec.Command("sleep", "600")
		app.Dir = dir
		if err := app.Start(); err == nil {
			_ = os.WriteFile(file, []byte(fmt.Sprint(app.Process.Pid)), 0o600)
		}
	}
	// As a store sealed on close: written only after a slow, clean stop.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM)
	go func() { _ = http.ListenAndServe(*listen, mux) }()
	<-stop
	time.Sleep(13 * time.Second)
	_ = os.WriteFile("sealed", []byte("yes"), 0o600)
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
	commits["1.0.0"], commits["2.0.0"], commits["9.9.9"] = shaA, shaB, shaA

	runLocal := func(extraEnv []string, args ...string) (string, error) {
		cmd := exec.Command(localSh, args...)
		cmd.Env = append(os.Environ(),
			"HANZO_DIR="+state,
			"CLOUD_REPO=file://"+bare,
			"GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_CONFIG_SYSTEM=/dev/null",
			"GITHUB_ACTIONS=",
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
	wantStampA := fmt.Sprintf("mode=pinned tag=1.0.0 sha=%s apps=all without=kafka,amqp", shaA)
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
	wantStampB := fmt.Sprintf("mode=pinned tag=2.0.0 sha=%s apps=all without=kafka,amqp", shaB)
	if stampB != wantStampB {
		t.Fatalf("stamp B = %q, want %q", stampB, wantStampB)
	}

	// A forge that does not answer fails the build; only a refusal leaves an app
	// out, and that build is not stamped as holding every app.
	stubs := filepath.Join(tmp, "stubs")
	stub := func(name, body string) {
		mustWrite(t, filepath.Join(stubs, name), "#!/bin/sh\n"+body+"\n")
		if err := os.Chmod(filepath.Join(stubs, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	stub("sleep", "exit 0")
	stub("hanzo", "exit 0")
	stub("go", `if [ "$1 $2" = "mod download" ]; then
  [ "$FORGE_SAYS" = outage ] && { echo "fatal: The requested URL returned error: 502" >&2; exit 1; }
  [ "$FORGE_SAYS" = refused ] && { echo "fatal: Authentication failed" >&2; exit 1; }
fi
if [ "$1" = list ] && [ "$FORGE_SAYS" = refused ]; then
  echo 'example.com/fakecloud/plugin/secret "github.com/luxfi/kms: not readable"'
  exit 0
fi
exec '`+goBin+`' "$@"`)
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer refusing.Close()
	forgeSays := func(what string) []string {
		return []string{"PATH=" + stubs + ":" + os.Getenv("PATH"), "FORGE=" + refusing.URL, "FORGE_SAYS=" + what,
			"NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1"}
	}
	writePin("1.0.0")
	if out, err := runLocal(forgeSays("outage"), "build"); err == nil || !strings.Contains(out, "[forge]") {
		t.Fatalf("build while the forge is down: err=%v out=%s", err, out)
	}
	if got := readStr(t, stampPath); got != wantStampB {
		t.Fatalf("a failed build changed the stamp: %q", got)
	}
	out, err := runLocal(forgeSays("refused"), "build")
	if err != nil || !strings.Contains(out, "apps not built") {
		t.Fatalf("build with a refused module: err=%v out=%s", err, out)
	}
	if got := readStr(t, stampPath); !strings.Contains(got, "apps=partial") || !strings.Contains(got, "missing=secret") || strings.Contains(got, "apps=all") {
		t.Fatalf("partial build stamped %q", got)
	}
	writePin("2.0.0")
	if out, err := runLocal(nil, "build"); err != nil {
		t.Fatalf("build after the outage: %v\n%s", err, out)
	}
	if got := readStr(t, stampPath); got != wantStampB {
		t.Fatalf("full build stamped %q", got)
	}

	// With the pinned commit here, the source repository is not needed.
	clone := filepath.Join(state, "cloud")
	runGit(t, clone, "remote", "set-url", "origin", filepath.Join(tmp, "gone.git"))
	if out, err := runLocal(nil, "build"); err != nil {
		t.Fatalf("build with an unreachable origin: %v\n%s", err, out)
	}
	runGit(t, clone, "remote", "set-url", "origin", "file://"+bare)

	// A tag that names another commit than the pinned one is not built.
	commits["1.0.0"] = shaB
	writePin("1.0.0")
	if out, err := runLocal(nil, "build"); err == nil || !strings.Contains(out, "refusing to build") {
		t.Fatalf("expected a moved tag to be refused, got err=%v out=%s", err, out)
	}
	if got := readStr(t, stampPath); got != wantStampB {
		t.Fatalf("stamp mutated on a moved tag: got %q", got)
	}
	commits["1.0.0"] = shaA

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

	// The home folder is never a state folder, and clean leaves an unmarked one alone.
	home := filepath.Join(tmp, "home")
	mustWrite(t, filepath.Join(home, "data", ".key"), "mine")
	if out, err := runLocal([]string{"HOME=" + home, "HANZO_DIR=" + home, "CONFIRM=data"}, "clean"); err == nil {
		t.Fatalf("clean accepted the home folder:\n%s", out)
	}
	if out, err := runLocal([]string{"HANZO_DIR=" + home, "CONFIRM=data"}, "clean"); err != nil || !strings.Contains(out, "not marked") {
		t.Fatalf("clean of an unmarked folder: err=%v out=%s", err, out)
	}
	if out, err := runLocal([]string{"HANZO_DIR=" + home}, "build"); err == nil || !strings.Contains(out, "not empty") {
		t.Fatalf("build claimed a folder it did not make: err=%v out=%s", err, out)
	}
	if got := readStr(t, filepath.Join(home, "data", ".key")); got != "mine" {
		t.Fatalf("data outside the stack changed: %q", got)
	}

	// A default state folder that is a link out of the repository is refused.
	outside := filepath.Join(tmp, "outside")
	mustWrite(t, filepath.Join(outside, ".universe"), "")
	mustWrite(t, filepath.Join(outside, "data", "keep"), "mine")
	if err := os.Symlink(outside, filepath.Join(repo, ".hanzo")); err != nil {
		t.Fatal(err)
	}
	if out, err := runLocal([]string{"HANZO_DIR=", "CONFIRM=data"}, "clean"); err == nil || !strings.Contains(out, "outside the repository") {
		t.Fatalf("clean followed a linked state folder: err=%v out=%s", err, out)
	}
	if got := readStr(t, filepath.Join(outside, "data", "keep")); got != "mine" {
		t.Fatalf("data outside the repository changed: %q", got)
	}

	// A managed source folder that is a link to a checkout is neither reset nor cleaned.
	linked := filepath.Join(tmp, "linked")
	mustWrite(t, filepath.Join(linked, ".universe"), "")
	if err := os.Symlink(overrideDir, filepath.Join(linked, "cloud")); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"build", "clean"} {
		if out, err := runLocal([]string{"HANZO_DIR=" + linked}, verb); err == nil || !strings.Contains(out, "is a link") {
			t.Fatalf("%s through a linked source folder: err=%v out=%s", verb, err, out)
		}
	}
	if got := strings.TrimSpace(runGit(t, overrideDir, "rev-parse", "HEAD")); got != shaA {
		t.Fatalf("linked checkout was moved to %s", got)
	}
	readStr(t, filepath.Join(overrideDir, "bin", ".built"))

	// 7. Running cloud from older revision reports mismatch without silently restarting it.
	port := freePortBlock(t)
	writePin("1.0.0")
	portEnv := []string{fmt.Sprintf("PORT=%d", port), "HANZOD_PORT=1", "APP_PORT=1", "TIMEOUT=15",
		"NETWORK=", "CLOUD_NETWORK=mainnet",
		"SQUARE_ENVIRONMENT=production", "SQUARE_ACCESS_TOKEN=production",
		"KUBECONFIG=" + filepath.Join(tmp, "kubeconfig"),
		"SOME_TOKEN=secret", "XDG_RUNTIME_DIR=/run/user/0",
		"CLOUD_IAM_ISSUER=https://elsewhere.test", "CLOUD_API_URL=https://elsewhere.test", "GIT_CONFIG_COUNT=0", "WANTED=yes", "PASS_ENV=WANTED CLOUD_NETWORK"}
	if out, err := runLocal(portEnv, "up"); err != nil {
		t.Fatalf("up 1.0.0 failed: %v\n%s", err, out)
	}
	t.Cleanup(func() { _, _ = runLocal(portEnv, "down") })
	pidBefore := readStr(t, filepath.Join(state, "run", "cloud.pid"))

	// Devnet although the caller's environment says mainnet, and nothing else of it.
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/env", port))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	got := "\n" + string(body) + "\n"
	for _, want := range []string{"WANTED=yes", "CLOUD_NETWORK=devnet", "O11Y_PROBES=false",
		fmt.Sprintf("CLOUD_IAM_ISSUER=http://127.0.0.1:%d", port), fmt.Sprintf("CLOUD_API_URL=http://127.0.0.1:%d", port), "HOME=" + filepath.Join(state, "home")} {
		if !strings.Contains(got, "\n"+want+"\n") {
			t.Fatalf("cloud lacks %q:\n%s", want, got)
		}
	}
	for _, leaked := range []string{"SOME_TOKEN", "SQUARE_ACCESS_TOKEN", "GIT_CONFIG_COUNT", "GIT_CONFIG_KEY", "PASS_ENV", "CLOUD_REPO", "XDG_RUNTIME_DIR"} {
		if strings.Contains(got, "\n"+leaked) {
			t.Fatalf("cloud was handed %s:\n%s", leaked, got)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(state, "run", "*.env")); len(left) != 0 {
		t.Fatalf("the environment file stayed on disk: %v", left)
	}
	refused := filepath.Join(tmp, "refused")
	out, err = runLocal(append(portEnv, "HANZO_DIR="+refused, "PASS_ENV=WANTED A=hunter2"), "up")
	if err == nil || !strings.Contains(out, "not one: A") || strings.Contains(out, "hunter2") {
		t.Fatalf("a bad PASS_ENV name: err=%v out=%s", err, out)
	}
	if left, _ := filepath.Glob(filepath.Join(refused, "run", "*.env")); len(left) != 0 {
		t.Fatalf("environment files stayed on disk: %v", left)
	}
	if out, err := runLocal(append(portEnv, "NETWORK=mainnet"), "up"); err == nil || !strings.Contains(out, "devnet or testnet") {
		t.Fatalf("expected NETWORK=mainnet to be refused, got err=%v out=%s", err, out)
	}

	writePin("2.0.0")
	out, err = runLocal(portEnv, "up")
	if err != nil {
		t.Fatalf("up while running older revision failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "different revision") || !strings.Contains(out, "not restarting") {
		t.Fatalf("expected revision mismatch warning without restart, got:\n%s", out)
	}
	// A recorded number reused by another job is neither believed nor signalled,
	// even one that leads a group and runs from the data folder.
	other := filepath.Join(tmp, "other")
	mustWrite(t, filepath.Join(other, "data", "keep"), "x")
	sleeper := exec.Command("sleep", "60")
	sleeper.Dir = filepath.Join(other, "data")
	sleeper.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sleeper.Process.Kill(); _, _ = sleeper.Process.Wait() })
	mustWrite(t, filepath.Join(other, "run", "cloud.pid"), fmt.Sprintf("%d\n", sleeper.Process.Pid))
	mustWrite(t, filepath.Join(other, "run", "cloud.start"), "another time\n")
	if out, err := runLocal([]string{"HANZO_DIR=" + other}, "down"); err == nil || !strings.Contains(out, "left alone") {
		t.Fatalf("down with a stale pid: err=%v out=%s", err, out)
	}
	if got := readStr(t, filepath.Join(other, "run", "cloud.pid")); got != fmt.Sprint(sleeper.Process.Pid) {
		t.Fatalf("down dropped the record of a process it did not stop: %q", got)
	}
	if err := sleeper.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("down signalled a process it did not start: %v", err)
	}

	// A stack on another network, or one from before networks were recorded, stops up.
	netFile := filepath.Join(state, "run", "cloud.net")
	if err := os.Remove(netFile); err != nil {
		t.Fatal(err)
	}
	if out, err := runLocal(portEnv, "up"); err == nil || !strings.Contains(out, "make down") {
		t.Fatalf("expected an unrecorded network to stop up, got err=%v out=%s", err, out)
	}

	pidAfter := readStr(t, filepath.Join(state, "run", "cloud.pid"))
	if pidAfter != pidBefore {
		t.Fatalf("cloud PID changed from %s to %s (must not silently restart)", pidBefore, pidAfter)
	}

	// Only up removes an environment file, and only its own.
	mustWrite(t, netFile, "devnet\n")
	stray := filepath.Join(state, "run", "cloud.999999.env")
	mustWrite(t, stray, "x")
	for _, verb := range []string{"status", "up"} {
		if out, err := runLocal(portEnv, verb); err != nil {
			t.Fatalf("%s: %v\n%s", verb, err, out)
		}
		readStr(t, stray)
	}

	// Another spelling of the state folder still finds and stops the same cloud.
	other = filepath.Dir(state) + "/./" + filepath.Base(state) + "/"
	if out, err := runLocal(append(portEnv, "HANZO_DIR="+other), "down"); err != nil || !strings.Contains(out, "[stop] cloud") {
		t.Fatalf("down by another spelling: err=%v out=%s", err, out)
	}
	// The stop was waited for, past ten seconds, so the store was written.
	if got := readStr(t, filepath.Join(state, "data", "sealed")); got != "yes" {
		t.Fatalf("down did not let the stack close its store: %q", got)
	}

	// The next start keeps the earlier run's log.
	mustWrite(t, filepath.Join(state, "run", "cloud.log"), "earlier run\n")
	if out, err := runLocal(portEnv, "up"); err != nil {
		t.Fatalf("up again: %v\n%s", err, out)
	}
	if got := readStr(t, filepath.Join(state, "run", "cloud.log.1")); got != "earlier run" {
		t.Fatalf("earlier log = %q", got)
	}
	if out, err := runLocal(portEnv, "down"); err != nil {
		t.Fatalf("down: %v\n%s", err, out)
	}

	// A host killed outright leaves its app processes: up refuses and suggests no
	// other port, clean refuses, and down stops them.
	// The lock holds only for a live local.sh of this checkout, started when it says.
	held := filepath.Join(state, "data", ".lock")
	launcher := exec.Command("bash", "-c", "sleep 60; true", localSh)
	if err := launcher.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = launcher.Process.Kill(); _, _ = launcher.Process.Wait() })
	mustWrite(t, held, fmt.Sprintf("%d %s", launcher.Process.Pid, startedOf(t, launcher.Process.Pid)))
	if out, err := runLocal(portEnv, "up"); err == nil || !strings.Contains(out, "holds") {
		t.Fatalf("up on a held data folder: err=%v out=%s", err, out)
	}
	// This test's own pid is alive but is no local.sh: the lock is stale.
	mustWrite(t, held, fmt.Sprintf("%d %s", os.Getpid(), startedOf(t, os.Getpid())))
	if out, err := runLocal(portEnv, "up"); err != nil {
		t.Fatalf("up over a stale lock: %v\n%s", err, out)
	}
	host, err := strconv.Atoi(readStr(t, filepath.Join(state, "run", "cloud.pid")))
	if err != nil {
		t.Fatal(err)
	}
	app, err := strconv.Atoi(readStr(t, filepath.Join(state, "data", "app.pid")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(app, syscall.SIGKILL) })
	elsewhere, err := strconv.Atoi(readStr(t, filepath.Join(state, "data", "elsewhere.pid")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(elsewhere, syscall.SIGKILL) })
	if group, err := syscall.Getpgid(app); err != nil || group != host {
		t.Fatalf("app process group = %d (%v), want the host's own %d", group, err, host)
	}
	if err := syscall.Kill(host, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	out, err = runLocal(portEnv, "up")
	if err == nil || !strings.Contains(out, "partly alive: run `make down`") || strings.Contains(out, "PORT=") {
		t.Fatalf("up over a partly alive run: err=%v out=%s", err, out)
	}
	if out, err := runLocal(portEnv, "clean"); err == nil {
		t.Fatalf("clean ran over a partly alive run:\n%s", out)
	}
	// Another time zone and locale read the same start time.
	out, err = runLocal(append(portEnv, "TZ=Asia/Tokyo", "LANG=de_DE.UTF-8"), "down")
	if err != nil || !strings.Contains(out, "stopping 2 processes") {
		t.Fatalf("down after a killed host: err=%v out=%s", err, out)
	}
	for _, pid := range []int{app, elsewhere} {
		if syscall.Kill(pid, 0) == nil {
			t.Fatalf("app process %d is still alive after down", pid)
		}
	}

	// make e2e runs every step on its own data and ports, and leaves nothing.
	bun := filepath.Join(tmp, "tools", "bun")
	okTool, err := exec.LookPath("true")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(bun), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(okTool, bun); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(repo, "e2e", "node_modules", ".keep"), "")
	if err := os.Remove(filepath.Join(repo, ".hanzo")); err != nil {
		t.Fatal(err)
	}
	out, err = runLocal([]string{"PATH=" + filepath.Join(tmp, "tools") + ":" + os.Getenv("PATH"), "TIMEOUT=30",
		"HANZO_DIR=", "NETWORK="}, "e2e")
	if err != nil || !strings.Contains(out, "[e2e] passed: 12 ok, 1 skipped") || strings.Contains(out, "[e2e] FAIL") ||
		strings.Contains(out, "[e2e] ok   accounts survive") {
		t.Fatalf("e2e: err=%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(repo, ".e2e", "data")); !os.IsNotExist(err) {
		t.Fatalf("e2e left its data: %v", err)
	}

	if out, err := runLocal([]string{"HANZO_DIR="}, "e2e_down"); err != nil {
		t.Fatalf("e2e_down after a clean run: %v\n%s", err, out)
	}

	// A process that exits while it is being recorded is not saved, and a record
	// with no start time holds nothing up.
	children := filepath.Join(state, "run", "cloud.children")
	mustWrite(t, children, "999998 \n")
	ps, err := exec.LookPath("ps")
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(tmp, "gone", "ps"), "#!/bin/sh\n'"+ps+"' \"$@\"\n[ \"$2\" != pid=,ppid= ] || echo \"999999 $(cat '"+filepath.Join(state, "run", "cloud.pid")+"')\"\n")
	if err := os.Chmod(filepath.Join(tmp, "gone", "ps"), 0o755); err != nil {
		t.Fatal(err)
	}
	gone := append(portEnv, "PATH="+filepath.Join(tmp, "gone")+":"+os.Getenv("PATH"))
	if out, err := runLocal(gone, "up"); err != nil {
		t.Fatalf("up over a record with no start time: %v\n%s", err, out)
	}
	if got := readStr(t, children); got == "" || strings.Contains(got, "99999") {
		t.Fatalf("recorded %q", got)
	}
	mustWrite(t, children, readStr(t, children)+"\n999999 \n")
	for _, verb := range []string{"down", "up", "down", "clean"} {
		if out, err := runLocal(portEnv, verb); err != nil {
			t.Fatalf("%s with an exited process on record: %v\n%s", verb, err, out)
		}
	}

	// In CI the token reaches the module download and nothing that runs code.
	seen := filepath.Join(tmp, "seen")
	stub("go", "echo \"$1 ${CLOUD_MODULE_TOKEN:-none}\" >>'"+seen+"'\nexec '"+goBin+"' \"$@\"")
	// A home of the job's own, keeping this machine's Go caches.
	inJob := []string{"PATH=" + stubs + ":" + os.Getenv("PATH"), "HANZO_DIR=", "GITHUB_ACTIONS=true", "HOME=" + filepath.Join(tmp, "jobhome")}
	for _, name := range []string{"GOCACHE", "GOMODCACHE", "GOPATH"} {
		value, err := exec.Command(goBin, "env", name).Output()
		if err != nil {
			t.Fatal(err)
		}
		inJob = append(inJob, name+"="+strings.TrimSpace(string(value)))
	}
	if err := os.MkdirAll(filepath.Join(tmp, "jobhome"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := runLocal(append(inJob, "CLOUD_MODULE_TOKEN="), "modules"); err == nil || !strings.Contains(out, "CI needs CLOUD_MODULE_TOKEN") {
		t.Fatalf("modules without the job's token: err=%v\n%s", err, out)
	}
	if out, err := runLocal(append(inJob, "CLOUD_MODULE_TOKEN=job-token"), "modules"); err != nil {
		t.Fatalf("modules: %v\n%s", err, out)
	}
	for _, line := range strings.Split(readStr(t, seen), "\n") {
		if strings.HasSuffix(line, "job-token") != strings.HasPrefix(line, "mod ") {
			t.Fatalf("go %q: the token belongs to the download alone", line)
		}
	}

	// With the environment file gone before it is read, nothing is started.
	shim := filepath.Join(tmp, "shim")
	ran := filepath.Join(tmp, "ran")
	mustWrite(t, filepath.Join(shim, "env"), "#!/bin/sh\n: >'"+ran+"'\nfor a in \"$@\"; do case \"$a\" in *.env) rm -f \"$a\";; esac; done\nexec /usr/bin/env \"$@\"\n")
	if err := os.Chmod(filepath.Join(shim, "env"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err = runLocal(append(portEnv, "PATH="+shim+":"+os.Getenv("PATH")), "up")
	if err == nil || !strings.Contains(out, "not started") {
		t.Fatalf("up without its environment file: err=%v out=%s", err, out)
	}
	readStr(t, ran)
	if _, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/readyz", port)); err == nil {
		t.Fatal("a cloud process is running without its environment")
	}
}

// startedOf reads a process's start time the way local.sh records it.
func startedOf(t *testing.T, pid int) string {
	t.Helper()
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		fields := strings.Fields(string(b[strings.LastIndex(string(b), ")")+1:]))
		return fields[19]
	}
	ps := exec.Command("ps", "-o", "lstart=", "-p", fmt.Sprint(pid))
	ps.Env = append(os.Environ(), "LC_ALL=C", "TZ=UTC0")
	out, err := ps.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(out)), " ")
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

func validRepoFixture(t *testing.T) string {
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
    mainnet: { networkId: 1, chainId: 96369, client: luxd, rpcUrl: https://api.lux.network/v1/chain/c/rpc }
    testnet: { networkId: 2, chainId: 96368, client: luxd, rpcUrl: https://api.lux.network/testnet/v1/chain/c/rpc }
    devnet:  { networkId: 3, chainId: 96367, client: luxd, rpcUrl: https://api.lux-dev.network/v1/chain/c/rpc }
  hanzo:
    mainnet: { networkId: 1, chainId: 36963, client: hanzod, rpcUrl: https://api.hanzo.network/v1/chain/hanzo/rpc }
    testnet: { networkId: 2, chainId: 36962, client: hanzod, rpcUrl: https://api.hanzo-test.network/v1/chain/hanzo/rpc }
    devnet:  { networkId: 3, chainId: 36964, client: hanzod, rpcUrl: https://api.hanzo-dev.network/v1/chain/hanzo/rpc }
  zoo:
    mainnet: { networkId: 1, chainId: 200200, client: zood, rpcUrl: https://api.zoo.network/v1/chain/zoo/rpc }
    testnet: { networkId: 2, chainId: 200201, client: zood, rpcUrl: https://api.zoo-test.network/v1/chain/zoo/rpc }
    devnet:  { networkId: 3, chainId: 200202, client: zood, rpcUrl: https://api.zoo-dev.network/v1/chain/zoo/rpc }
`)
	mustWrite(t, filepath.Join(dir, "profiles", "base.yaml"), `profile: base
namespace: hanzo
services:
  hanzod: { replicas: 1 }
  luxd: { replicas: 1 }
  zood: { replicas: 1 }
`)
	return dir
}

func TestRunPinAndLoadErrors(t *testing.T) {
	root := repoRoot(t)
	rel, err := runPin(root, "cloud")
	if err != nil {
		t.Fatalf("runPin cloud: %v", err)
	}
	if rel.Tag == "" {
		t.Fatal("expected non-empty cloud tag")
	}

	if _, err := runPin(root, "nonexistent-release"); err == nil || !strings.Contains(err.Error(), "unknown release") {
		t.Fatalf("expected unknown release error, got: %v", err)
	}

	dir := t.TempDir()
	if _, err := runPin(dir, "cloud"); err == nil || !strings.Contains(err.Error(), "releases.yaml") {
		t.Fatalf("expected missing releases.yaml error, got: %v", err)
	}

	mustWrite(t, filepath.Join(dir, "releases.yaml"), `releases:
  src:
    sourceOnly: true
    source: github.com/hanzoai/src
`)
	if _, err := runPin(dir, "src"); err == nil || !strings.Contains(err.Error(), "has no tag") {
		t.Fatalf("expected has no tag error, got: %v", err)
	}

	mustWrite(t, filepath.Join(dir, "releases.yaml"), ":\n  - [unclosed")
	if _, err := runPin(dir, "src"); err == nil || !strings.Contains(err.Error(), "parse") {
		t.Fatalf("expected parse error, got: %v", err)
	}

	// loadUniverse error progression across each YAML file.
	for _, failFile := range []string{"releases.yaml", "services.yaml", "networks.yaml", "profiles/bad.yaml"} {
		badDir := validRepoFixture(t)
		target := filepath.Join(badDir, failFile)
		if failFile == "profiles/bad.yaml" {
			mustWrite(t, target, ":\n  [bad")
		} else {
			_ = os.Remove(target)
		}
		if _, err := loadUniverse(badDir); err == nil {
			t.Fatalf("expected loadUniverse error when %s is invalid/missing", failFile)
		}
	}
}

func TestRunCheckComprehensiveBranches(t *testing.T) {
	t.Run("missing universe fails", func(t *testing.T) {
		if err := runCheck(t.TempDir()); err == nil {
			t.Fatal("expected runCheck error on empty dir")
		}
	})

	t.Run("empty releases and release field validation", func(t *testing.T) {
		dir := validRepoFixture(t)
		mustWrite(t, filepath.Join(dir, "releases.yaml"), "releases: {}\n")
		err := runCheck(dir)
		if err == nil || !strings.Contains(err.Error(), "empty releases map") {
			t.Fatalf("expected empty releases map error, got: %v", err)
		}

		dir2 := validRepoFixture(t)
		mustWrite(t, filepath.Join(dir2, "releases.yaml"), `releases:
  hanzod:
    repo: ""
    tag: "latest"
    digest: bad
    source: ""
  luxd:
    sourceOnly: true
    repo: ghcr.io/luxfi/node
    digest: sha256:66d420cf74de5a2bc54741ea3f26280c25505794dde08c18d87203312aaa6adb
    source: github.com/luxfi/node
  zood:
    sourceOnly: true
    source: github.com/zooai/node
`)
		err = runCheck(dir2)
		if err == nil {
			t.Fatal("expected multiple release validation errors")
		}
		for _, want := range []string{"missing source", "missing repo", "invalid tag", "must match sha256", "sourceOnly forbids repo/digest"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q in error:\n%v", want, err)
			}
		}
	})

	t.Run("valid sourceOnly release passes", func(t *testing.T) {
		dir := validRepoFixture(t)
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
  helper:
    sourceOnly: true
    source: github.com/hanzoai/helper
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
  helper:
    release: helper
    kind: Deployment
    binary: /usr/local/bin/helper
    ports: [{ name: http, port: 8080, protocol: TCP }]
    zapPort: 9653
    healthz: tcp:zap
`)
		mustWrite(t, filepath.Join(dir, "profiles", "base.yaml"), `profile: base
namespace: hanzo
services:
  hanzod: { replicas: 1 }
  luxd: { replicas: 1 }
  zood: { replicas: 1 }
  helper: { replicas: 1 }
`)
		if err := runCheck(dir); err != nil {
			t.Fatalf("expected sourceOnly service fixture to pass, got: %v", err)
		}
	})

	t.Run("service validation branches", func(t *testing.T) {
		dir := validRepoFixture(t)
		mustWrite(t, filepath.Join(dir, "services.yaml"), `services:
  hanzod:
    release: missing-rel
    kind: CronJob
    binary: ""
    ports: []
    healthz: ""
  luxd:
    release: luxd
    kind: StatefulSet
    binary: /usr/local/bin/luxd
    ports: [{ name: "", port: 0 }]
    healthz: /v1/health
  zood:
    release: zood
    kind: StatefulSet
    binary: /usr/local/bin/zood
    ports: [{ name: http, port: 9630 }]
    healthz: /v1/health
`)
		err := runCheck(dir)
		if err == nil {
			t.Fatal("expected service validation errors")
		}
		for _, want := range []string{"unknown release", "invalid kind", "missing binary", "must declare at least one port", "missing healthz", "invalid port"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q in error:\n%v", want, err)
			}
		}
	})

	t.Run("network matrix errors", func(t *testing.T) {
		dir := validRepoFixture(t)
		mustWrite(t, filepath.Join(dir, "networks.yaml"), `networks:
  lux:
    mainnet: { networkId: 99, chainId: 0, client: nope, rpcUrl: http://bad }
    testnet: { networkId: 2, chainId: 96368, client: luxd, rpcUrl: https://api.lux.network/testnet/v1/chain/c/rpc }
  hanzo:
    mainnet: { networkId: 1, chainId: 36963, client: hanzod, rpcUrl: https://api.hanzo.network/v1/chain/hanzo/rpc }
    testnet: { networkId: 2, chainId: 36962, client: hanzod, rpcUrl: https://api.hanzo-test.network/v1/chain/hanzo/rpc }
    devnet:  { networkId: 3, chainId: 36964, client: hanzod, rpcUrl: https://api.hanzo-dev.network/v1/chain/hanzo/rpc }
`)
		err := runCheck(dir)
		if err == nil {
			t.Fatal("expected network errors")
		}
		for _, want := range []string{
			"expected 3 families",
			"missing family \"zoo\"",
			"expected 3 environments",
			"missing environment \"devnet\"",
			"networkId=99 want 1",
			"invalid chainId 0",
			"unknown client release \"nope\"",
			"missing in services.yaml",
			"invalid rpcUrl",
		} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q in error:\n%v", want, err)
			}
		}
	})

	t.Run("profile validation and orphaned service", func(t *testing.T) {
		dir := validRepoFixture(t)
		_ = os.Remove(filepath.Join(dir, "profiles", "base.yaml"))
		err := runCheck(dir)
		if err == nil || !strings.Contains(err.Error(), "no profile files found") {
			t.Fatalf("expected no profile files found, got: %v", err)
		}

		dir2 := validRepoFixture(t)
		mustWrite(t, filepath.Join(dir2, "profiles", "base.yaml"), `profile: wrong-name
namespace: ""
services: {}
`)
		err = runCheck(dir2)
		if err == nil {
			t.Fatal("expected profile validation errors")
		}
		for _, want := range []string{"must match filename", "missing namespace", "empty services map", "orphaned service"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q in error:\n%v", want, err)
			}
		}

		dir3 := validRepoFixture(t)
		mustWrite(t, filepath.Join(dir3, "profiles", "base.yaml"), `profile: base
namespace: hanzo
capabilities:
  tag: allowed-in-capabilities
services:
  hanzod:
    replicas: 0
    env:
      image: allowed-in-env
    args:
      - --flag
  luxd: {}
  ghost: { replicas: 1 }
`)
		err = runCheck(dir3)
		if err == nil {
			t.Fatal("expected replicas & unknown service errors")
		}
		for _, want := range []string{"replicas must be >= 1", "missing replicas", "unknown service \"ghost\"", "services.zood: orphaned service"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q in error:\n%v", want, err)
			}
		}
		if strings.Contains(err.Error(), "forbidden key") {
			t.Fatalf("capabilities/env keys must not trigger forbidden key, got: %v", err)
		}
	})

	t.Run("repo hygiene forbidden literal and secret pattern", func(t *testing.T) {
		dir := validRepoFixture(t)
		mustWrite(t, filepath.Join(dir, "README.md"), "Do not use /"+"api"+"/v1, play"+"wright, et"+"cd, ki"+"ne, na"+"ts://, mpc-"+"node, su"+"do, user="+"root, execstartpre="+"+, runasuser: "+"0, privileged: "+"true, or d"+"ds here.\n")
		mustWrite(t, filepath.Join(dir, "e2e", "tests", "bad.ts"), "const k = \""+"sk-"+"ABCDEFGHIJKLMNOPQRSTUVWX\";\n")
		err := runCheck(dir)
		if err == nil {
			t.Fatal("expected hygiene errors")
		}
		for _, want := range []string{
			"forbidden token \"/api/\"",
			"forbidden token \"playwright\"",
			"forbidden token \"etcd\"",
			"forbidden token \"kine\"",
			"forbidden token \"nats://\"",
			"forbidden token \"mpc-node\"",
			"forbidden token \"sudo\"",
			"forbidden token \"user=root\"",
			"forbidden token \"execstartpre=+\"",
			"forbidden token \"runasuser: 0\"",
			"forbidden token \"privileged: true\"",
			"private customer enclave token",
			"matches secret token pattern",
		} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q in error:\n%v", want, err)
			}
		}
	})
}

func TestRunRenderBranchesAndProbes(t *testing.T) {
	dir := validRepoFixture(t)
	mustWrite(t, filepath.Join(dir, "releases.yaml"), `releases:
  hanzod:
    repo: ghcr.io/hanzoai/node
    tag: "v0.2.5"
    digest: sha256:e5d1ee0c01e21b7dadfb18333490c949fcf0b5e0e198ba5bbb32dd1dfa3d6368
    source: github.com/hanzoai/node
  srcapp:
    sourceOnly: true
    source: github.com/hanzoai/srcapp
`)
	mustWrite(t, filepath.Join(dir, "services.yaml"), `services:
  hanzod:
    release: hanzod
    kind: StatefulSet
    binary: /usr/local/bin/hanzod
    ports:
      - { name: http, port: 3690, protocol: TCP }
      - { name: monitor, port: 8222 }
    zapPort: 9653
    healthz: monitor:/healthz
  srcapp:
    release: srcapp
    kind: Deployment
    binary: /usr/local/bin/srcapp
    ports:
      - { name: sql, port: 5432 }
    zapPort: 9651
    healthz: tcp:zap
  execapp:
    release: srcapp
    kind: StatefulSet
    binary: /usr/local/bin/execapp
    ports:
      - { name: sql, port: 5432 }
    healthz: exec:pg_isready -U hanzo -h 127.0.0.1 -p 5432
  brokenrel:
    release: nope
    kind: Deployment
    binary: /bin/x
    ports: [{ name: http, port: 80 }]
    healthz: /healthz
`)
	mustWrite(t, filepath.Join(dir, "profiles", "k8s.yaml"), `profile: k8s
namespace: custom-ns
renderTarget: kubernetes
capabilities:
  gpu: true
services:
  hanzod: { replicas: 1 }
  srcapp: { replicas: 2 }
  execapp: { replicas: 1 }
`)
	mustWrite(t, filepath.Join(dir, "profiles", "badsvc.yaml"), `profile: badsvc
namespace: hanzo
services:
  doesnotexist: { replicas: 1 }
`)
	mustWrite(t, filepath.Join(dir, "profiles", "badrel.yaml"), `profile: badrel
namespace: hanzo
services:
  brokenrel: { replicas: 1 }
`)

	out, err := runRender(dir, []string{"k8s", " "})
	if err != nil {
		t.Fatalf("runRender k8s: %v", err)
	}
	for _, want := range []string{
		"renderTarget: kubernetes",
		"namespace: custom-ns",
		"sourceOnly: true",
		"protocol: TCP",
		"port: monitor",
		"tcpSocket: true",
		"pg_isready",
		"port: zap",
		"port: 9653",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in rendered output:\n%s", want, out)
		}
	}

	if _, err := runRender(t.TempDir(), []string{"k8s"}); err == nil {
		t.Fatal("expected loadUniverse error on empty dir")
	}
	if _, err := runRender(dir, []string{"", "  "}); err == nil || !strings.Contains(err.Error(), "no profiles specified") {
		t.Fatalf("expected no profiles specified error, got: %v", err)
	}
	if _, err := runRender(dir, []string{"missing"}); err == nil || !strings.Contains(err.Error(), "unknown profile") {
		t.Fatalf("expected unknown profile error, got: %v", err)
	}
	if _, err := runRender(dir, []string{"badsvc"}); err == nil || !strings.Contains(err.Error(), "references unknown service") {
		t.Fatalf("expected unknown service error, got: %v", err)
	}
	if _, err := runRender(dir, []string{"badrel"}); err == nil || !strings.Contains(err.Error(), "references unknown release") {
		t.Fatalf("expected unknown release error, got: %v", err)
	}
}

func TestRunAppsAllVerdicts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/iam":
			w.Header().Set("content-type", "application/json")
			_, _ = io.WriteString(w, `{"operations":[{"method":"POST","href":"/v1/iam/login"},{"method":"GET","href":"/v1/iam/items/{id}"},{"method":"GET","href":"/v1/iam/health"}]}`)
		case "/v1/iam/health":
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		case "/v1/hanzo/billing":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"auth required"}`)
		case "/v1/refused":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "service unavailable temporarily")
		case "/v1/noroute":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "404 no such route")
		case "/v1/boom":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, strings.Repeat("fatal upstream error ", 10))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	manifest := filepath.Join(t.TempDir(), "apps.go")
	mustWrite(t, manifest, `package manifest
var Apps = []App{
	// non-matching comment
	{Name: "ignored_empty", Prefixes: []string{}},
	{Name: "iam", Prefixes: []string{"/legacy", "/v1/iam"}},
	{Name: "billing", Prefixes: []string{"/v1/:org/billing"}},
	{Name: "refused", Prefixes: []string{"/v1/refused"}},
	{Name: "absent_one", Prefixes: []string{"/v1/absent1"}},
	{Name: "absent_two", Prefixes: []string{"/v1/absent2"}},
	{Name: "noroute", Prefixes: []string{"/v1/noroute"}},
	{Name: "boom", Prefixes: []string{"/v1/boom"}},
}
`)

	// Passing subset (without noroute/boom) returns nil.
	passManifest := filepath.Join(t.TempDir(), "pass_apps.go")
	mustWrite(t, passManifest, `package manifest
var Apps = []App{
	{Name: "iam", Prefixes: []string{"/legacy", "/v1/iam"}},
	{Name: "billing", Prefixes: []string{"/v1/:org/billing"}},
	{Name: "refused", Prefixes: []string{"/v1/refused"}},
	{Name: "absent_one", Prefixes: []string{"/v1/absent1"}},
	{Name: "absent_two", Prefixes: []string{"/v1/absent2"}},
}
`)
	if err := runApps(srv.URL, passManifest, []string{"absent_one absent_two"}); err != nil {
		t.Fatalf("expected passing runApps, got: %v", err)
	}

	// Failing manifest catches 404 "no such route" and 500.
	err := runApps(srv.URL, manifest, []string{"absent_one absent_two"})
	if err == nil || !strings.Contains(err.Error(), "2 app checks failed") {
		t.Fatalf("expected 2 app checks failed, got: %v", err)
	}

	// Closed server tests network error path (code == 0 -> FAIL).
	srv.Close()
	if err := runApps(srv.URL, passManifest, nil); err == nil || !strings.Contains(err.Error(), "app checks failed") {
		t.Fatalf("expected network error FAIL, got: %v", err)
	}

	// Unreadable manifest returns error.
	if err := runApps(srv.URL, filepath.Join(t.TempDir(), "missing.go"), nil); err == nil {
		t.Fatal("expected missing manifest error")
	}
}

func TestMainDispatchSuccessAndCLIErrorPaths(t *testing.T) {
	if os.Getenv("UNIVERSE_CLI_HELPER") == "1" {
		raw := os.Getenv("UNIVERSE_CLI_ARGS")
		if raw == "" {
			os.Args = []string{"universe"}
		} else {
			os.Args = append([]string{"universe"}, strings.Split(raw, "|")...)
		}
		main()
		return
	}

	root := repoRoot(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	manifest := filepath.Join(t.TempDir(), "apps.go")
	mustWrite(t, manifest, `package m
var Apps = []App{{Name: "okapp", Prefixes: []string{"/v1/ok"}}}
`)

	origArgs := os.Args
	origStdout := os.Stdout
	t.Cleanup(func() {
		os.Args = origArgs
		os.Stdout = origStdout
	})

	runInProcess := func(args ...string) string {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = w
		os.Args = append([]string{origArgs[0]}, args...)
		main()
		_ = w.Close()
		out, _ := io.ReadAll(r)
		_ = r.Close()
		os.Stdout = origStdout
		os.Args = origArgs
		return string(out)
	}

	if out := runInProcess("check", "--root", root); !strings.Contains(out, "universe check ok") {
		t.Fatalf("main check output = %q", out)
	}
	if out := runInProcess("render", "--root", root, "--profile", "local"); !strings.Contains(out, "profile: local") {
		t.Fatalf("main render output = %q", out)
	}
	if out := runInProcess("pin", "--root", root, "cloud"); strings.TrimSpace(out) == "" {
		t.Fatal("main pin returned empty output")
	}
	if out := runInProcess("apps", srv.URL, manifest); !strings.Contains(out, "ok 1, refuse 0, absent 0, FAIL 0") {
		t.Fatalf("main apps output = %q", out)
	}

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no args", nil, "usage: universe"},
		{"unknown subcommand", []string{"nope"}, "unknown subcommand"},
		{"check bad root", []string{"check", "--root", filepath.Join(t.TempDir(), "missing")}, "releases.yaml"},
		{"render missing profile", []string{"render", "--root", root}, "render requires --profile"},
		{"render bad profile", []string{"render", "--root", root, "--profile", "nope"}, "unknown profile"},
		{"pin missing arg", []string{"pin", "--root", root}, "usage: universe pin"},
		{"pin unknown id", []string{"pin", "--root", root, "nope"}, "unknown release"},
		{"apps missing args", []string{"apps", "http://127.0.0.1:1"}, "usage: universe apps"},
		{"apps missing file", []string{"apps", srv.URL, filepath.Join(t.TempDir(), "missing.go")}, "no such file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestMainDispatchSuccessAndCLIErrorPaths$")
			cmd.Env = append(os.Environ(),
				"UNIVERSE_CLI_HELPER=1",
				"UNIVERSE_CLI_ARGS="+strings.Join(tc.args, "|"),
			)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("expected exit error for %v, got success:\n%s", tc.args, out)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Fatalf("expected %q in output:\n%s", tc.want, out)
			}
		})
	}
}
