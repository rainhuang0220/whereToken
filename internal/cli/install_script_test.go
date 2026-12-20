package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestInstallScriptMentionsReleaseAssets(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "scripts", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, want := range []string{
		"wheretoken_${os}_${arch}.tar.gz",
		"github.com/rainhuang0220/whereToken",
		"darwin", "linux", "amd64", "arm64",
		"checksums.txt", "sha256",
		"WHERETOKEN_RELEASE_URL",
		"releases/latest/download",
		"export PATH=",
		"$HOME/.local/bin",
		"${BIN_DIR}/wheretoken",
		".zshrc",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("install.sh missing %q", want)
		}
	}
	if strings.Contains(s, "go install") || strings.Contains(s, "go_fallback") {
		t.Fatal("failed releases must not run Go")
	}
	if strings.Contains(s, "GOPATH") || strings.Contains(s, "go env GOPATH") {
		t.Fatal("install.sh must not print a GOPATH lecture")
	}
	if strings.Contains(s, "eyJ") {
		t.Fatal("install.sh must not contain JWT material")
	}
	if strings.Contains(s, "next: wheretoken") {
		t.Fatal("install.sh must not tell this shell to type a bare wheretoken")
	}
}

func TestInstallPS1MentionsWindowsZip(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "scripts", "install.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, want := range []string{
		"wheretoken_windows_${goarch}.zip",
		"wheretoken.exe",
		"github.com/rainhuang0220/whereToken",
		"amd64", "arm64",
		"checksums.txt",
		"SHA256",
		"releases/latest/download",
		"SetEnvironmentVariable",
		"wheretoken.exe",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("install.ps1 missing %q", want)
		}
	}
	if strings.Contains(s, "GOPATH") {
		t.Fatal("install.ps1 must not print a GOPATH lecture")
	}
	if strings.Contains(s, "eyJ") {
		t.Fatal("install.ps1 must not contain JWT material")
	}
	if !strings.Contains(s, "PROCESSOR_ARCHITEW6432") {
		t.Fatal("install.ps1 must honor PROCESSOR_ARCHITEW6432 (32-bit PowerShell on 64-bit Windows)")
	}
	if strings.Contains(s, "go install") {
		t.Fatal("install.ps1 must fail clearly on download errors, not fall back to go install")
	}
	if regexp.MustCompile(`(?i)(?m)^\s*exit\b`).MatchString(s) {
		t.Fatal("install.ps1 must not call exit; that closes the irm | iex host instead of returning to the prompt")
	}
	if !strings.Contains(s, "& {") {
		t.Fatal("install.ps1 must wrap the body in & { } so irm | iex does not leak ErrorActionPreference")
	}
}

func TestInstallCMDUsesCurlTarCertutil(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "scripts", "install.cmd"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, want := range []string{
		"curl.exe",
		"tar.exe",
		"certutil",
		"checksums.txt",
		"wheretoken_windows_%GOARCH%.zip",
		"wheretoken.exe",
		"LOCALAPPDATA",
		"update",
		"uninstall",
		"find.exe",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("install.cmd missing %q", want)
		}
	}
	if strings.Contains(s, "eyJ") {
		t.Fatal("install.cmd must not contain JWT material")
	}
	if !strings.Contains(s, "PROCESSOR_ARCHITEW6432") {
		t.Fatal("install.cmd must honor PROCESSOR_ARCHITEW6432")
	}
	if !strings.Contains(s, "setlocal") {
		t.Fatal("install.cmd is expected to use setlocal for delayed expansion")
	}
	if !regexp.MustCompile(`endlocal(?:\s*&\s*endlocal)?\s*&\s*set "PATH=%(?:PATH|WT_PATH)%"`).MatchString(s) {
		t.Fatal(`setlocal rolls back PATH when the batch exits; persist the caller's PATH with endlocal & set "PATH=..."`)
	}
	if strings.Contains(s, `echo ;%PATH%;`) || strings.Contains(s, `echo ;!UPATH!;`) {
		t.Fatal(`install.cmd must not echo unquoted PATH; metacharacters like & would be parsed`)
	}
	if !strings.Contains(s, `echo ";%PATH%;"`) {
		t.Fatal(`install.cmd must quote PATH when piping to find.exe`)
	}
}

func TestGoreleaserShipsManCompletionsAndLicense(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, want := range []string{"LICENSE", "README.md", "CHANGELOG.md", "docs/wheretoken.1", "docs/cli-json.schema.json", "completions/*", "nfpms:", "deb", "rpm", "disable: true"} {
		if !strings.Contains(s, want) {
			t.Errorf("goreleaser missing %q", want)
		}
	}
	i := strings.Index(s, "archives:")
	j := strings.Index(s, "checksum:")
	if i < 0 || j <= i {
		t.Fatal("goreleaser archives block missing")
	}
	if !strings.Contains(s[i:j], "docs/wheretoken.1") {
		t.Fatal("GitHub Release tarball must include the man page, not only the .deb/.rpm")
	}
}

func TestGitHubWorkflowsPinActionSHAs(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Join(filepath.Dir(file), "..", "..", "ci", "github-workflows")
	sha := regexp.MustCompile(`^[0-9a-f]{40}$`)
	uses := regexp.MustCompile(`uses:\s+(\S+)`)
	for _, name := range []string{"ci.yml", "release.yml", "pages.yml"} {
		body, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range uses.FindAllStringSubmatch(string(body), -1) {
			ref := m[1]
			_, at, ok := strings.Cut(ref, "@")
			if !ok {
				t.Errorf("%s: uses %s has no ref", name, ref)
				continue
			}
			if !sha.MatchString(at) {
				t.Errorf("%s: unpinned action %s", name, ref)
			}
		}
	}
}

func TestCIRunsGovulncheck(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Join(filepath.Dir(file), "..", "..")
	for _, rel := range []string{
		filepath.Join(".github", "workflows", "ci.yml"),
		filepath.Join("ci", "github-workflows", "ci.yml"),
	} {
		body, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		s := string(body)
		if !strings.Contains(s, "scripts/govulncheck.sh") {
			t.Fatalf("%s must run scripts/govulncheck.sh", rel)
		}
		if !strings.Contains(s, "go vet ./...") {
			t.Fatalf("%s must run go vet like make ci", rel)
		}
	}
}

func TestGitHubActionsWorkflowsAreInstalled(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Join(filepath.Dir(file), "..", "..")
	for _, name := range []string{"ci.yml", "release.yml", "pages.yml"} {
		want, err := os.ReadFile(filepath.Join(root, "ci", "github-workflows", name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(root, ".github", "workflows", name))
		if err != nil {
			t.Fatalf("GitHub Actions only runs files under .github/workflows (%s): %v", name, err)
		}
		if string(got) != string(want) {
			t.Fatalf(".github/workflows/%s drifted from ci/github-workflows/%s", name, name)
		}
	}
}

func TestCIRunsGofmt(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "ci", "github-workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "gofmt -l") {
		t.Fatal("ci.yml should fail the build when gofmt -l is non-empty")
	}
}

func TestInstallDocsDoNotClaimLiveNpmPackage(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Join(filepath.Dir(file), "..", "..")
	for _, rel := range []string{"README.md", "scripts/install.sh", "scripts/install.ps1", "docs/wheretoken.1"} {
		body, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		s := string(body)
		if strings.Contains(s, "npm install -g wheretoken") || strings.Contains(s, "npx wheretoken") {
			t.Errorf("%s advertises unpublished npm package", rel)
		}
	}
	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), "not on the npm registry") {
		t.Fatal("README should say the npm package is not on the registry yet")
	}
	curl := "curl -fsSL https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.sh | bash"
	irm := "irm https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.ps1 | iex"
	goInstall := "go install github.com/rainhuang0220/whereToken/cmd/wheretoken@latest"
	rs := string(readme)
	if !strings.Contains(rs, curl) {
		t.Fatal("README must show the curl | bash one-liner")
	}
	if !strings.Contains(rs, irm) {
		t.Fatal("README must show the PowerShell irm | iex one-liner")
	}
	cmd := `curl.exe -fsSL -o "%TEMP%\wt-install.cmd" https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.cmd && call "%TEMP%\wt-install.cmd"`
	if !strings.Contains(rs, cmd) {
		t.Fatal("README must show the Command Prompt curl.exe install.cmd one-liner using call and quoted TEMP")
	}
	if strings.Contains(rs, "Open a new terminal if the command is not on") {
		t.Fatal("README must not tell users to reopen the terminal as the normal Windows install path")
	}
	ci := strings.Index(rs, curl)
	gi := strings.Index(rs, goInstall)
	if gi >= 0 && ci > gi {
		t.Fatal("README should lead with curl | bash, then go install as an alternative")
	}
	if strings.Contains(rs, "GOPATH") {
		t.Fatal("README must not lecture GOPATH; binary install is the default")
	}
	if strings.Contains(rs, "Pushing those files needs a GitHub token") {
		t.Fatal("README must not tell strangers that Actions is blocked on workflow scope")
	}
	for _, want := range []string{"unsigned", "brew tap rainhuang0220/wheretoken", "not on the npm registry", "signed in"} {
		if !strings.Contains(strings.ToLower(rs), strings.ToLower(want)) && !strings.Contains(rs, want) {
			t.Errorf("README missing honest not-yet %q", want)
		}
	}
	if !strings.Contains(rs, "unsigned") {
		t.Fatal("README should say GitHub binaries are unsigned")
	}
	if !strings.Contains(rs, "brew tap rainhuang0220/wheretoken") || !strings.Contains(rs, "brew install wheretoken") {
		t.Fatal("README should show brew tap rainhuang0220/wheretoken then brew install wheretoken")
	}
	if strings.Contains(rs, "no Homebrew tap") || strings.Contains(rs, "There is **no Homebrew tap**") {
		t.Fatal("README must not claim there is no Homebrew tap after the tap exists")
	}
	if !strings.Contains(rs, "signed in") && !strings.Contains(rs, "已登录") {
		t.Fatal("README should say Trae/Cursor token columns need those apps signed in")
	}
}

func TestHomebrewFormulaIsHeadBuild(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "Formula", "wheretoken.rb"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, want := range []string{`class Wheretoken`, `head "https://github.com/rainhuang0220/whereToken.git"`, "./cmd/wheretoken", "docs/wheretoken.1", "bash_completion", "zsh_completion", "fish_completion"} {
		if !strings.Contains(s, want) {
			t.Errorf("formula missing %q", want)
		}
	}
	if !strings.Contains(s, "sha256") || !strings.Contains(s, "archive/refs/tags/v") {
		t.Fatal("formula should pin a GitHub tag tarball SHA256 so brew install ./Formula works without --HEAD")
	}
}

func TestManPageMentionsJSONSchema(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "docs", "wheretoken.1"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, want := range []string{"cli-json.schema.json", "JWT", "127.0.0.1", "--offline", "--width", "--version", "install.sh", "go install", "--port", "--today --kimi", "unsigned", "brew tap rainhuang0220/wheretoken", "COLUMNS", "FORCE_COLOR", "刷新", "xai", "Community Rank", "DO_NOT_TRACK", "Does not upload", "估价", "uploaded", "not $0", "not #0"} {
		if !strings.Contains(s, want) {
			t.Errorf("man page missing %q", want)
		}
	}
	if strings.Contains(s, "GOPATH") {
		t.Fatal("man page must not lecture GOPATH")
	}
}

func TestCommunityFileDocsNameWindowsLayout(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Join(filepath.Dir(file), "..", "..")
	for _, rel := range []string{"docs/community.md", "docs/wheretoken.1"} {
		body, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		s := string(body)
		if !strings.Contains(s, "~/.config/wheretoken") {
			t.Errorf("%s must name the Unix community.json directory", rel)
		}
		if !strings.Contains(s, "%APPDATA%") {
			t.Errorf("%s must name the Windows community.json directory", rel)
		}
	}
}

func TestReleaseWorkflowInstallsNodeBeforeGoreleaser(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "ci", "github-workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.Contains(s, "setup-node") {
		t.Fatal("release.yml must setup Node so goreleaser can build web/")
	}
	if !strings.Contains(s, "49933ea5288caeca8642d1e84afbd3f7d6820020") {
		t.Fatal("release.yml should pin setup-node to the same SHA as ci.yml")
	}
	for _, want := range []string{
		"secrets.MACOS_SIGN_P12",
		"secrets.MACOS_SIGN_PASSWORD",
		"secrets.MACOS_NOTARY_KEY",
		"secrets.MACOS_NOTARY_KEY_ID",
		"secrets.MACOS_NOTARY_ISSUER_ID",
		"workflow_dispatch:",
		"pull_request:",
		"--skip=publish",
		"environment: macos-signing",
		"environment: windows-signing",
		"azure/login@",
		"azure/artifact-signing-action@",
		"needs: [package, macos, windows]",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("release.yml missing signing gate %q", want)
		}
	}
	for _, bad := range []string{"publishing unsigned", "GITHUB_ENV", "pull_request_target", "--clobber"} {
		if strings.Contains(s, bad) {
			t.Errorf("release workflow must not include %q", bad)
		}
	}
	if !oidcOnlyInWindowsJob(s) {
		t.Fatal("only the Windows signing job may request OIDC tokens")
	}
}

// Check the workflow's block-style job permissions. End the scope at the
// next sibling, regardless of which job follows Windows or the checkout EOL.
func oidcOnlyInWindowsJob(workflow string) bool {
	var windows, permissions bool
	grants := 0
	for raw := range strings.Lines(workflow) {
		line := strings.TrimRight(raw, "\r\n \t")
		if line == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if !strings.HasPrefix(line, "    ") {
			windows = line == "  windows:"
		}
		if !strings.HasPrefix(line, "      ") {
			permissions = line == "    permissions:"
		}
		if strings.Contains(line, "id-token:") {
			if !windows || !permissions || line != "      id-token: write" {
				return false
			}
			grants++
		}
	}
	return grants == 1
}

func TestReleaseOIDCScopeAcrossCheckouts(t *testing.T) {
	const jobs = "jobs:\n  windows:\n    runs-on: windows-2025\n"
	const permission = "    permissions:\n      id-token: write\n"
	for _, tc := range []struct {
		name, workflow string
		want           bool
	}{
		{"windows", jobs + permission, true},
		{"absent", jobs, false},
		{"other job", jobs + "  other:\n" + permission, false},
		{"duplicate", jobs + permission + "  publish:\n" + permission, false},
		{"outside permissions", jobs + "    env:\n      id-token: write\n", false},
	} {
		for _, eol := range []string{"\n", "\r\n"} {
			if oidcOnlyInWindowsJob(strings.ReplaceAll(tc.workflow, "\n", eol)) != tc.want {
				t.Errorf("%s with line ending %q: expected %t", tc.name, eol, tc.want)
			}
		}
	}
}

func TestMacOSSigningDocListsSecretNamesOnly(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "docs", "macos-signing.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, want := range []string{
		"MACOS_SIGN_P12",
		"MACOS_SIGN_PASSWORD",
		"MACOS_NOTARY_KEY",
		"MACOS_NOTARY_KEY_ID",
		"MACOS_NOTARY_ISSUER_ID",
		"Never paste",
		"Developer ID Application", "Public Trust", "MACOS_TEAM_ID",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("macos-signing.md missing %q", want)
		}
	}
	if strings.Contains(s, "BEGIN CERTIFICATE") || strings.Contains(s, "-----BEGIN") {
		t.Fatal("macos-signing.md must not contain certificate material")
	}
}

func TestPackageReleaseScriptNamesChecksums(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "scripts", "package-release.sh"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	for _, want := range []string{
		"wheretoken_${goos}_${goarch}.tar.gz",
		"wheretoken_windows_${goarch}.zip",
		"checksums.txt",
		"main.version",
		"darwin", "linux", "windows", "amd64", "arm64",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("package-release.sh missing %q", want)
		}
	}
}

func bashRelease(t *testing.T) (script, url string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("bash installer")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl")
	}
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar")
	}

	osName := runtime.GOOS
	arch := runtime.GOARCH
	asset := fmt.Sprintf("wheretoken_%s_%s.tar.gz", osName, arch)

	payload := []byte("#!/bin/sh\nif [ \"$1\" = --version ]; then echo wheretoken 0.1.0; else echo ran-stub; fi\n")
	var tarbuf bytes.Buffer
	gz := gzip.NewWriter(&tarbuf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: "wheretoken", Mode: 0755, Size: int64(len(payload))}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	archive := tarbuf.Bytes()
	sum := sha256.Sum256(archive)
	checksums := fmt.Sprintf("%x  %s\n", sum, asset)

	mux := http.NewServeMux()
	mux.HandleFunc("/"+asset, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	})
	mux.HandleFunc("/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, checksums)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "scripts", "install.sh"), srv.URL
}

const testUnixPath = "/usr/bin:/bin:/usr/sbin:/sbin"

func TestInstallShDownloadsVerifiedRelease(t *testing.T) {
	script, url := bashRelease(t)
	prefix := t.TempDir()
	home := t.TempDir()
	cmd := exec.Command("bash", script)
	cmd.Env = []string{
		"PREFIX=" + prefix,
		"SHELL=/bin/zsh",
		"HOME=" + home,
		"WHERETOKEN_RELEASE_URL=" + url,
		"PATH=" + testUnixPath,
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("install.sh: %v\n%s", err, out)
	}
	got := string(out)
	if strings.Contains(got, "GOPATH") {
		t.Fatalf("GOPATH lecture:\n%s", got)
	}
	bin := filepath.Join(prefix, "bin", "wheretoken")
	st, err := os.Stat(bin)
	if err != nil {
		t.Fatalf("binary missing: %v\n%s", err, got)
	}
	if st.Mode()&0o111 == 0 {
		t.Fatalf("binary not executable: %v", st.Mode())
	}
	if !strings.Contains(got, bin) {
		t.Fatalf("should print the one command that runs the binary:\n%s", got)
	}
	if strings.Contains(got, "next: wheretoken") {
		t.Fatalf("do not ask for a second PATH step:\n%s", got)
	}
	if !strings.Contains(got, "not on this shell's PATH") || strings.Contains(got, "command available") {
		t.Fatalf("must explain that the parent shell cannot yet resolve it:\n%s", got)
	}
	rc, err := os.ReadFile(filepath.Join(home, ".zshrc"))
	if err != nil {
		t.Fatalf("expected PATH written to fake HOME/.zshrc: %v\n%s", err, got)
	}
	if !strings.Contains(string(rc), filepath.Join(prefix, "bin")) {
		t.Fatalf("zshrc missing bindir:\n%s", rc)
	}
}

func TestInstallShRejectsChecksumMismatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash installer")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl")
	}

	osName := runtime.GOOS
	arch := runtime.GOARCH
	asset := fmt.Sprintf("wheretoken_%s_%s.tar.gz", osName, arch)
	archive := []byte("not-a-real-tarball")
	checksums := fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte("other")), asset)

	mux := http.NewServeMux()
	mux.HandleFunc("/"+asset, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	})
	mux.HandleFunc("/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, checksums)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	script := filepath.Join(filepath.Dir(file), "..", "..", "scripts", "install.sh")
	cmd := exec.Command("bash", script)
	cmd.Env = append(os.Environ(),
		"PREFIX="+t.TempDir(),
		"WHERETOKEN_RELEASE_URL="+srv.URL,
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected checksum failure\n%s", out)
	}
	if strings.Contains(string(out), "GOPATH") {
		t.Fatalf("GOPATH lecture on checksum failure:\n%s", out)
	}
}

// Keep the bootstrap and the user's next commands in a single parent shell.
// The installer runs in a child, just as it does with curl | bash.
func TestInstallShResolvesInParentShell(t *testing.T) {
	script, url := bashRelease(t)
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath(shell); err != nil {
				t.Skip(shell)
			}
			home := t.TempDir()
			first := filepath.Join(home, "Some User ! & $test %VAR%", "bin")
			if err := os.MkdirAll(first, 0755); err != nil {
				t.Fatal(err)
			}
			pathValue := first + ":" + filepath.Join(home, ".local", "bin") + ":" + testUnixPath
			cmd := exec.Command(shell, "-f", "-c", `
set -e
before=$PATH
cat "$1" | bash
test "$before" = "$PATH"
test "$(command -v wheretoken)" = "$2/wheretoken"
test "$(wheretoken --version)" = "wheretoken 0.1.0"
test "$(wheretoken)" = "ran-stub"
`, "smoke", script, first)
			cmd.Env = []string{"HOME=" + home, "PATH=" + pathValue, "WHERETOKEN_RELEASE_URL=" + url}
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "command available") {
				t.Fatalf("same-shell resolution: %v\n%s", err, out)
			}
			if _, err := os.Stat(filepath.Join(home, ".zshrc")); !os.IsNotExist(err) {
				t.Fatal("changed shell startup despite available user PATH")
			}
		})
	}
}

func TestInstallShDoesNotClaimShadowedBinary(t *testing.T) {
	script, url := bashRelease(t)
	home := t.TempDir()
	first := filepath.Join(home, "bin")
	dest := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(first, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first, "wheretoken"), []byte("#!/bin/sh\necho other\n"), 0755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script)
	cmd.Env = []string{"HOME=" + home, "PATH=" + first + ":" + dest + ":" + testUnixPath, "BIN_DIR=" + dest, "WHERETOKEN_RELEASE_URL=" + url}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "shadowed") || strings.Contains(string(out), "command available") {
		t.Fatalf("shadowed install: %v\n%s", err, out)
	}
}

func TestInstallShQuotesPersistentPath(t *testing.T) {
	script, url := bashRelease(t)
	home := t.TempDir()
	dest := filepath.Join(home, "Custom dir $literal ! & 'quoted'", "bin")
	cmd := exec.Command("bash", "--noprofile", "--norc", "-c", `
set -e
bash "$1"
bash "$1"
source "$HOME/.zshrc"
test "$(command -v wheretoken)" = "$BIN_DIR/wheretoken"
test "$PATH" = "$BIN_DIR:$2"
`, "check", script, testUnixPath)
	cmd.Env = []string{"HOME=" + home, "SHELL=/bin/zsh", "BIN_DIR=" + dest, "PATH=" + testUnixPath, "WHERETOKEN_RELEASE_URL=" + url}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("literal PATH not preserved: %v\n%s", err, out)
	}
}

func TestInstallShNoUserPathReportsPending(t *testing.T) {
	script, url := bashRelease(t)
	home := t.TempDir()
	cmd := exec.Command("bash", script)
	cmd.Env = []string{"HOME=" + home, "SHELL=/bin/bash", "PATH=" + testUnixPath, "WHERETOKEN_RELEASE_URL=" + url}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "not on this shell's PATH") || !strings.Contains(string(out), "export PATH=") || strings.Contains(string(out), "command available") {
		t.Fatalf("unresolved install: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "bin", "wheretoken")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".bashrc")); err != nil {
		t.Fatal(err)
	}
}

func TestInstallShDoesNotEscapeHomeThroughDefaultSymlink(t *testing.T) {
	script, url := bashRelease(t)
	home := t.TempDir()
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(home, ".local")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script)
	cmd.Env = []string{"HOME=" + home, "PATH=" + testUnixPath, "WHERETOKEN_RELEASE_URL=" + url}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("unexpected success: %s", out)
	}
	if _, err := os.Stat(filepath.Join(other, "bin")); !os.IsNotExist(err) {
		t.Fatal("created files outside HOME through a symlink")
	}
}
