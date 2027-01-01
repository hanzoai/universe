package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type ReleasesFile struct {
	Releases map[string]Release `yaml:"releases"`
}

type Release struct {
	Repo       string `yaml:"repo"`
	Tag        string `yaml:"tag"`
	Digest     string `yaml:"digest"`
	Commit     string `yaml:"commit"`
	SourceOnly bool   `yaml:"sourceOnly"`
	Source     string `yaml:"source"`
}

type ServicesFile struct {
	Services map[string]Service `yaml:"services"`
}

type Port struct {
	Name     string `yaml:"name"`
	Port     int    `yaml:"port"`
	Protocol string `yaml:"protocol,omitempty"`
}

type Service struct {
	Release string `yaml:"release"`
	Kind    string `yaml:"kind"`
	Binary  string `yaml:"binary"`
	Ports   []Port `yaml:"ports"`
	ZapPort int    `yaml:"zapPort,omitempty"`
	Healthz string `yaml:"healthz"`
}

type NetworksFile struct {
	Networks map[string]map[string]Network `yaml:"networks"`
}

type Network struct {
	NetworkID int    `yaml:"networkId"`
	ChainID   int    `yaml:"chainId"`
	Client    string `yaml:"client"`
	RPCURL    string `yaml:"rpcUrl"`
}

type ProfileFile struct {
	Profile      string                    `yaml:"profile"`
	Namespace    string                    `yaml:"namespace"`
	RenderTarget string                    `yaml:"renderTarget,omitempty"`
	Capabilities map[string]any            `yaml:"capabilities"`
	Services     map[string]map[string]any `yaml:"services"`
}

type Universe struct {
	Releases map[string]Release
	Services map[string]Service
	Networks map[string]map[string]Network
	Profiles map[string]ProfileFile
}

var (
	digestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	commitRe = regexp.MustCompile(`^[0-9a-f]{40}$`)
	rpcURLRe = regexp.MustCompile(`^https://.+/v1/chain/(c|zoo|hanzo)/rpc$`)
	secretRe = regexp.MustCompile(`(sk-[A-Za-z0-9]{20,}|gh[po]_[A-Za-z0-9]{20,})`)
	ddsRe    = regexp.MustCompile(`(?i)\b` + `d` + `ds\b`)

	families     = []string{"lux", "hanzo", "zoo"}
	environments = map[string]int{"mainnet": 1, "testnet": 2, "devnet": 3}

	forbiddenProfileKeys = map[string]bool{
		"image": true, "repo": true, "repository": true, "tag": true,
		"digest": true, "binary": true, "kind": true, "ports": true,
		"zap": true, "zapPort": true, "probes": true,
	}

	forbiddenLiterals = []string{
		"/" + "api" + "/",
		"cloud" + "flared",
		"digital" + "ocean",
		"10.0." + "0.",
		"hanzo-" + "inc/",
		"prime256" + "v1",
		"-d" + "gx",
		"-e" + "vo",
		"-v" + "an",
		":" + "latest",
		"clickhouse-" + "server",
		"clickhouse-" + "keeper",
		"/etc/postgresql/" + "postgresql.conf",
		"play" + "wright",
		"puppe" + "teer",
		"et" + "cd",
		"ki" + "ne",
		"zoo" + "keeper",
		"pat" + "roni",
		"senti" + "nel",
		"liquidity." + "io",
		"sat" + "schel",
		"rabbit" + "mq",
		"na" + "ts://",
		"mpc-" + "node",
		"-head" + "less",
		"-p" + "db",
		"su" + "do",
		"user=" + "root",
		"execstartpre=" + "+",
		"runasuser: " + "0",
		"privileged: " + "true",
	}
)

func main() {
	if len(os.Args) < 2 {
		die("usage: universe <check|render|pin|network|apps> [flags]")
	}
	switch os.Args[1] {
	case "check":
		fs := flag.NewFlagSet("check", flag.ExitOnError)
		root := fs.String("root", ".", "repository root")
		_ = fs.Parse(os.Args[2:])
		if err := runCheck(*root); err != nil {
			die(err.Error())
		}
		fmt.Println("universe check ok")
	case "render":
		fs := flag.NewFlagSet("render", flag.ExitOnError)
		root := fs.String("root", ".", "repository root")
		profile := fs.String("profile", "", "profile name (or comma-separated list)")
		_ = fs.Parse(os.Args[2:])
		if *profile == "" {
			die("render requires --profile <name>[,<name2>...]")
		}
		out, err := runRender(*root, strings.Split(*profile, ","))
		if err != nil {
			die(err.Error())
		}
		fmt.Print(out)
	case "pin":
		fs := flag.NewFlagSet("pin", flag.ExitOnError)
		root := fs.String("root", ".", "repository root")
		commit := fs.Bool("commit", false, "print the pinned commit, not the tag")
		_ = fs.Parse(os.Args[2:])
		if fs.NArg() != 1 {
			die("usage: universe pin [--root dir] [--commit] <release-id>")
		}
		rel, err := runPin(*root, fs.Arg(0))
		if err != nil {
			die(err.Error())
		}
		if !*commit {
			fmt.Println(rel.Tag)
		} else if rel.Commit == "" {
			die(fmt.Sprintf("release %q pins no commit", fs.Arg(0)))
		} else {
			fmt.Println(rel.Commit)
		}
	case "network":
		fs := flag.NewFlagSet("network", flag.ExitOnError)
		root := fs.String("root", ".", "repository root")
		ids := fs.Bool("ids", false, "print only the declared ids")
		_ = fs.Parse(os.Args[2:])
		if fs.NArg() != 1 {
			die("usage: universe network [--root dir] [--ids] <mainnet|testnet|devnet>")
		}
		probe := health
		if *ids {
			probe = nil
		}
		out, err := runNetwork(*root, fs.Arg(0), probe)
		if err != nil {
			die(err.Error())
		}
		fmt.Print(out)
	case "apps":
		if len(os.Args) < 4 {
			die("usage: universe apps <base-url> <manifest.go> [skipped...]")
		}
		if err := runApps(os.Args[2], os.Args[3], os.Args[4:]); err != nil {
			die(err.Error())
		}
	default:
		die("unknown subcommand: " + os.Args[1])
	}
}

func die(msg string) {
	fmt.Fprintln(os.Stderr, "[error]", msg)
	os.Exit(1)
}

func loadYAML(path string, dst any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := yaml.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func loadUniverse(root string) (*Universe, error) {
	var rf ReleasesFile
	if err := loadYAML(filepath.Join(root, "releases.yaml"), &rf); err != nil {
		return nil, err
	}
	var sf ServicesFile
	if err := loadYAML(filepath.Join(root, "services.yaml"), &sf); err != nil {
		return nil, err
	}
	var nf NetworksFile
	if err := loadYAML(filepath.Join(root, "networks.yaml"), &nf); err != nil {
		return nil, err
	}
	matches, err := filepath.Glob(filepath.Join(root, "profiles", "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	profiles := make(map[string]ProfileFile, len(matches))
	for _, p := range matches {
		var pf ProfileFile
		if err := loadYAML(p, &pf); err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(filepath.Base(p), ".yaml")
		profiles[name] = pf
	}
	return &Universe{
		Releases: rf.Releases,
		Services: sf.Services,
		Networks: nf.Networks,
		Profiles: profiles,
	}, nil
}

func runPin(root, id string) (Release, error) {
	var rf ReleasesFile
	if err := loadYAML(filepath.Join(root, "releases.yaml"), &rf); err != nil {
		return Release{}, err
	}
	rel, ok := rf.Releases[id]
	if !ok {
		return Release{}, fmt.Errorf("unknown release %q", id)
	}
	if rel.Tag == "" {
		return Release{}, fmt.Errorf("release %q has no tag", id)
	}
	return rel, nil
}

// runNetwork lists what networks.yaml declares for one environment. With a
// probe it adds each network's client, RPC URL and what its health check says.
func runNetwork(root, env string, probe func(rpcURL string) string) (string, error) {
	if _, ok := environments[env]; !ok {
		return "", fmt.Errorf("unknown network %q: mainnet, testnet or devnet", env)
	}
	var nf NetworksFile
	if err := loadYAML(filepath.Join(root, "networks.yaml"), &nf); err != nil {
		return "", err
	}
	var out strings.Builder
	for _, fam := range families {
		n, ok := nf.Networks[fam][env]
		if !ok {
			return "", fmt.Errorf("networks.yaml declares no %s %s", fam, env)
		}
		fmt.Fprintf(&out, "%-6s %-8s networkId %d  chainId %d\n", fam, env, n.NetworkID, n.ChainID)
		if probe != nil {
			fmt.Fprintf(&out, "       client %s  %s\n       %s\n", n.Client, n.RPCURL, probe(n.RPCURL))
		}
	}
	return out.String(), nil
}

// health asks the public endpoint beside an RPC URL, without credentials.
func health(rpcURL string) string {
	base, _, _ := strings.Cut(rpcURL, "/v1/")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(base + "/healthz")
	if err != nil {
		return base + "/healthz: no answer"
	}
	resp.Body.Close()
	return fmt.Sprintf("%s/healthz: HTTP %d", base, resp.StatusCode)
}

func runCheck(root string) error {
	u, err := loadUniverse(root)
	if err != nil {
		return err
	}
	var errs []string
	addErr := func(f string, args ...any) { errs = append(errs, fmt.Sprintf(f, args...)) }

	if len(u.Releases) == 0 {
		addErr("releases.yaml: empty releases map")
	}
	for id, r := range u.Releases {
		if r.Commit != "" && !commitRe.MatchString(r.Commit) {
			addErr("releases.%s: commit %q must be 40 hex", id, r.Commit)
		}
		if r.Source == "" {
			addErr("releases.%s: missing source", id)
		}
		if r.SourceOnly {
			if r.Repo != "" || r.Digest != "" {
				addErr("releases.%s: sourceOnly forbids repo/digest", id)
			}
			continue
		}
		if r.Repo == "" {
			addErr("releases.%s: missing repo", id)
		}
		if r.Tag == "" || r.Tag == "latest" {
			addErr("releases.%s: invalid tag %q", id, r.Tag)
		}
		if !digestRe.MatchString(r.Digest) {
			addErr("releases.%s: digest %q must match sha256:<64 hex>", id, r.Digest)
		}
	}

	usedReleases := map[string]bool{}
	for name, s := range u.Services {
		if _, ok := u.Releases[s.Release]; !ok {
			addErr("services.%s: unknown release %q", name, s.Release)
		} else {
			usedReleases[s.Release] = true
		}
		if s.Kind != "Deployment" && s.Kind != "StatefulSet" && s.Kind != "DaemonSet" {
			addErr("services.%s: invalid kind %q", name, s.Kind)
		}
		if s.Binary == "" {
			addErr("services.%s: missing binary", name)
		}
		if len(s.Ports) == 0 {
			addErr("services.%s: must declare at least one port", name)
		}
		for _, p := range s.Ports {
			if p.Name == "" || p.Port <= 0 {
				addErr("services.%s: invalid port %+v", name, p)
			}
		}
		if s.Healthz == "" {
			addErr("services.%s: missing healthz", name)
		}
	}

	// 3x3 network totality & unique chainId
	if len(u.Networks) != len(families) {
		addErr("networks.yaml: expected %d families, got %d", len(families), len(u.Networks))
	}
	seenChainIDs := map[int]string{}
	for _, fam := range families {
		envs, ok := u.Networks[fam]
		if !ok {
			addErr("networks.yaml: missing family %q", fam)
			continue
		}
		if len(envs) != len(environments) {
			addErr("networks.%s: expected %d environments, got %d", fam, len(environments), len(envs))
		}
		for env, wantNetID := range environments {
			n, ok := envs[env]
			if !ok {
				addErr("networks.%s: missing environment %q", fam, env)
				continue
			}
			cell := fam + "-" + env
			if n.NetworkID != wantNetID {
				addErr("networks.%s: networkId=%d want %d", cell, n.NetworkID, wantNetID)
			}
			if n.ChainID <= 0 {
				addErr("networks.%s: invalid chainId %d", cell, n.ChainID)
			} else if prev, dup := seenChainIDs[n.ChainID]; dup {
				addErr("networks.%s: duplicate chainId %d (already used by %s)", cell, n.ChainID, prev)
			} else {
				seenChainIDs[n.ChainID] = cell
			}
			if _, ok := u.Releases[n.Client]; !ok {
				addErr("networks.%s: unknown client release %q", cell, n.Client)
			} else {
				usedReleases[n.Client] = true
			}
			if _, ok := u.Services[n.Client]; !ok {
				addErr("networks.%s: client %q missing in services.yaml", cell, n.Client)
			}
			if !rpcURLRe.MatchString(n.RPCURL) {
				addErr("networks.%s: invalid rpcUrl %q", cell, n.RPCURL)
			}
		}
	}

	// Profiles: strict thin-delta check + AST key scan
	if len(u.Profiles) == 0 {
		addErr("profiles/: no profile files found")
	}
	usedServices := map[string]bool{}
	for name, pf := range u.Profiles {
		if pf.Profile != name {
			addErr("profiles/%s.yaml: profile field %q must match filename", name, pf.Profile)
		}
		if pf.Namespace == "" {
			addErr("profiles/%s.yaml: missing namespace", name)
		}
		if len(pf.Services) == 0 {
			addErr("profiles/%s.yaml: empty services map", name)
		}
		for svcName, delta := range pf.Services {
			if _, ok := u.Services[svcName]; !ok {
				addErr("profiles/%s.yaml: unknown service %q", name, svcName)
			} else {
				usedServices[svcName] = true
			}
			if u.Services[svcName].Kind == "DaemonSet" {
				// A DaemonSet runs exactly one pod per machine; a count would mean nothing.
				if _, ok := delta["replicas"]; ok {
					addErr("profiles/%s.yaml: services.%s runs one per machine (DaemonSet); remove replicas", name, svcName)
				}
				if p, ok := delta["persistence"].(map[string]any); ok && p["enabled"] == true {
					if hp, _ := p["hostPath"].(string); !strings.HasPrefix(hp, "/") {
						addErr("profiles/%s.yaml: services.%s.persistence needs an absolute hostPath (DaemonSet)", name, svcName)
					}
				}
			} else if r, ok := delta["replicas"]; ok {
				if n, ok := r.(int); !ok || n < 1 {
					addErr("profiles/%s.yaml: services.%s.replicas must be >= 1", name, svcName)
				}
			} else {
				addErr("profiles/%s.yaml: services.%s missing replicas", name, svcName)
			}
		}
		if err := scanProfileAST(filepath.Join(root, "profiles", name+".yaml"), &errs); err != nil {
			addErr("%v", err)
		}
	}

	// Zero orphaned releases or services
	for id := range u.Releases {
		if !usedReleases[id] {
			addErr("releases.%s: orphaned release (unreferenced by services.yaml or networks.yaml)", id)
		}
	}
	for name := range u.Services {
		if !usedServices[name] {
			addErr("services.%s: orphaned service (unreferenced by any profile)", name)
		}
	}

	// Repository hygiene scan
	if err := scanRepoHygiene(root, &errs); err != nil {
		addErr("%v", err)
	}

	if len(errs) > 0 {
		sort.Strings(errs)
		return fmt.Errorf("validation failed (%d errors):\n  - %s", len(errs), strings.Join(errs, "\n  - "))
	}
	return nil
}

func scanProfileAST(path string, errs *[]string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var node yaml.Node
	if err := yaml.Unmarshal(b, &node); err != nil {
		return err
	}
	var walk func(n *yaml.Node, trail string)
	walk = func(n *yaml.Node, trail string) {
		if n.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(n.Content); i += 2 {
				k, v := n.Content[i].Value, n.Content[i+1]
				next := k
				if trail != "" {
					next = trail + "." + k
				}
				if forbiddenProfileKeys[k] && !strings.HasPrefix(trail, "capabilities") && !strings.HasSuffix(trail, ".env") {
					*errs = append(*errs, fmt.Sprintf("%s: forbidden key %q at %s", filepath.Base(path), k, next))
				}
				walk(v, next)
			}
			return
		}
		for _, c := range n.Content {
			walk(c, trail)
		}
	}
	walk(&node, "")
	return nil
}

func scanRepoHygiene(root string, errs *[]string) error {
	scanTargets := []string{
		"releases.yaml", "services.yaml", "networks.yaml",
		"Makefile", "hanzo.yml", "README.md",
		"profiles", "charts", "scripts", "e2e/tests", "e2e/package.json",
	}
	checkFile := func(full string) {
		rel, _ := filepath.Rel(root, full)
		b, err := os.ReadFile(full)
		if err != nil {
			return
		}
		text := string(b)
		lower := strings.ToLower(text)
		for _, lit := range forbiddenLiterals {
			if strings.Contains(lower, strings.ToLower(lit)) {
				*errs = append(*errs, fmt.Sprintf("hygiene: %s contains forbidden token %q", rel, lit))
			}
		}
		if secretRe.MatchString(text) {
			*errs = append(*errs, fmt.Sprintf("hygiene: %s matches secret token pattern", rel))
		}
		if ddsRe.MatchString(text) {
			*errs = append(*errs, fmt.Sprintf("hygiene: %s contains private customer enclave token", rel))
		}
	}
	for _, target := range scanTargets {
		p := filepath.Join(root, target)
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			checkFile(p)
			continue
		}
		_ = filepath.WalkDir(p, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			checkFile(path)
			return nil
		})
	}
	return nil
}

func runRender(root string, profileNames []string) (string, error) {
	u, err := loadUniverse(root)
	if err != nil {
		return "", err
	}
	out := map[string]any{
		"renderTarget": "all",
		"capabilities": map[string]any{},
		"services":     map[string]any{},
	}
	caps := out["capabilities"].(map[string]any)
	svcs := out["services"].(map[string]any)

	var names []string
	for _, raw := range profileNames {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		pf, ok := u.Profiles[name]
		if !ok {
			return "", fmt.Errorf("unknown profile %q", name)
		}
		names = append(names, name)
		if _, set := out["namespace"]; !set && pf.Namespace != "" {
			out["namespace"] = pf.Namespace
		}
		if pf.RenderTarget != "" {
			out["renderTarget"] = pf.RenderTarget
		}
		for k, v := range pf.Capabilities {
			caps[k] = v
		}
		for svcName, delta := range pf.Services {
			svcDef, ok := u.Services[svcName]
			if !ok {
				return "", fmt.Errorf("profile %q references unknown service %q", name, svcName)
			}
			rel, ok := u.Releases[svcDef.Release]
			if !ok {
				return "", fmt.Errorf("service %q references unknown release %q", svcName, svcDef.Release)
			}
			svcs[svcName] = buildHelmService(svcDef, rel, delta)
		}
	}
	if len(names) == 0 {
		return "", fmt.Errorf("no profiles specified")
	}
	out["profile"] = strings.Join(names, "-")
	b, err := yaml.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func buildHelmService(svc Service, rel Release, delta map[string]any) map[string]any {
	m := map[string]any{
		"kind":   svc.Kind,
		"binary": svc.Binary,
	}
	if rel.SourceOnly {
		m["sourceOnly"] = true
	} else {
		m["image"] = map[string]any{
			"repository": rel.Repo,
			"tag":        rel.Tag,
			"digest":     rel.Digest,
		}
	}
	ports := make([]map[string]any, 0, len(svc.Ports))
	for _, p := range svc.Ports {
		pm := map[string]any{"name": p.Name, "containerPort": p.Port}
		if p.Protocol != "" {
			pm["protocol"] = p.Protocol
		}
		ports = append(ports, pm)
	}
	m["ports"] = ports
	if svc.ZapPort > 0 {
		m["zap"] = map[string]any{"enabled": true, "port": svc.ZapPort}
	}
	m["probes"] = buildProbes(svc)
	for k, v := range delta {
		m[k] = v
	}
	return m
}

func buildProbes(svc Service) map[string]any {
	if strings.HasPrefix(svc.Healthz, "exec:") {
		cmd := strings.Fields(strings.TrimPrefix(svc.Healthz, "exec:"))
		probe := map[string]any{"enabled": true, "exec": cmd}
		return map[string]any{"liveness": probe, "readiness": probe}
	}
	if strings.HasPrefix(svc.Healthz, "tcp:") {
		port := strings.TrimPrefix(svc.Healthz, "tcp:")
		probe := map[string]any{"enabled": true, "tcpSocket": true, "port": port}
		return map[string]any{"liveness": probe, "readiness": probe}
	}
	port, path := svc.Ports[0].Name, svc.Healthz
	if idx := strings.Index(svc.Healthz, ":/"); idx > 0 {
		port = svc.Healthz[:idx]
		path = svc.Healthz[idx+1:]
	}
	probe := map[string]any{"enabled": true, "path": path, "port": port}
	return map[string]any{"liveness": probe, "readiness": probe}
}

var (
	appNameRe   = regexp.MustCompile(`\{Name: "([^"]+)"`)
	appPrefixRe = regexp.MustCompile(`Prefixes: \[\]string\{([^}]*)\}`)
	quotedRe    = regexp.MustCompile(`"([^"]+)"`)
)

func runApps(base, manifestPath string, skippedArgs []string) error {
	b, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	skipped := map[string]bool{}
	for _, s := range skippedArgs {
		for _, tok := range strings.Fields(s) {
			skipped[tok] = true
		}
	}
	client := &http.Client{
		Timeout:   40 * time.Second,
		Transport: &http.Transport{Proxy: nil},
	}
	readURL := func(p string) (int, string) {
		resp, err := client.Get(base + p)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return resp.StatusCode, string(body)
	}

	counts := map[string]int{"ok": 0, "refuse": 0, "absent": 0, "FAIL": 0}
	for _, line := range strings.Split(string(b), "\n") {
		nm, pm := appNameRe.FindStringSubmatch(line), appPrefixRe.FindStringSubmatch(line)
		if nm == nil || pm == nil {
			continue
		}
		name := nm[1]
		var prefixes []string
		for _, q := range quotedRe.FindAllStringSubmatch(pm[1], -1) {
			prefixes = append(prefixes, q[1])
		}
		if len(prefixes) == 0 {
			continue
		}
		prefix := prefixes[0]
		for _, p := range prefixes {
			if strings.HasPrefix(p, "/v1/") {
				prefix = p
				break
			}
		}
		prefix = strings.ReplaceAll(prefix, ":org", "hanzo")

		var verdict, codeStr, note string
		if skipped[name] {
			verdict, codeStr, note = "absent", "-", "not built for this stack"
		} else {
			path := prefix
			code, body := readURL(prefix)
			var desc struct {
				Operations []struct {
					Method string `json:"method"`
					Href   string `json:"href"`
				} `json:"operations"`
			}
			if json.Unmarshal([]byte(body), &desc) == nil {
				for _, op := range desc.Operations {
					if op.Method == "GET" && !strings.Contains(op.Href, "{") {
						path = op.Href
						break
					}
				}
			}
			if path != prefix {
				code, body = readURL(path)
			}
			note = strings.Join(strings.Fields(body), " ")
			if len(note) > 110 {
				note = note[:110]
			}
			codeStr = fmt.Sprintf("%d", code)
			switch {
			case code == 503:
				verdict = "refuse"
			case code == 0 || code >= 500 || (code == 404 && strings.Contains(body, "no such route")):
				verdict = "FAIL"
			default:
				verdict, note = "ok", path
			}
		}
		counts[verdict]++
		fmt.Printf("%-7s%-14s%-5s%s\n", verdict, name, codeStr, note)
	}
	fmt.Printf("ok %d, refuse %d, absent %d, FAIL %d\n", counts["ok"], counts["refuse"], counts["absent"], counts["FAIL"])
	if counts["FAIL"] > 0 {
		return fmt.Errorf("%d app checks failed", counts["FAIL"])
	}
	return nil
}
