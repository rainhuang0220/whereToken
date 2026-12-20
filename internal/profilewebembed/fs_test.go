package profilewebembed

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/jpeg"
	"strings"
	"testing"
)

func TestShellAssetsAreContentAddressed(t *testing.T) {
	html, err := Read("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := strings.ReplaceAll(string(html), "\r\n", "\n")
	for _, name := range []string{"assets/profile.css", "assets/lang.js", "assets/messages.js", "assets/profile.js", "assets/paper.js"} {
		body, err := Read(name)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
		sum := sha256.Sum256(body)
		want := "./" + name + "?v=" + hex.EncodeToString(sum[:])
		if !strings.Contains(page, want) {
			t.Fatalf("index.html missing %s", want)
		}
	}
	if strings.Contains(page, "profile.json?v=") {
		t.Fatal("snapshot url must stay separate from the asset revision")
	}
	if strings.Contains(page, `id="apply-github" hidden`) {
		t.Fatal("apply control starts hidden")
	}
}

func TestLivePageHasNoDashboardAPIs(t *testing.T) {
	js, err := Read("assets/profile.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(js)
	for _, bad := range []string{"/api/summary", "/api/v1/sync", "/api/v1/dashboard", "/api/v1/account", "/api/v1/devices", "wheretoken login", "wheretoken sync", "community"} {
		if strings.Contains(s, bad) {
			t.Fatalf("forbidden %q", bad)
		}
	}
	if !strings.Contains(s, "/api/v1/public-profile/") {
		t.Fatal("live page does not request the hosted public profile")
	}
	if !strings.Contains(s, "./profile.json") {
		t.Fatal("must fetch ./profile.json")
	}
}

func TestPhysicalNewspaperBundleIsEmbedded(t *testing.T) {
	script, err := Read("assets/paper-3d.js")
	if err != nil {
		t.Fatal(err)
	}
	worker, err := Read("assets/paper-worker.js")
	if err != nil {
		t.Fatal(err)
	}
	workerHash := sha256.Sum256(worker)
	if !bytes.Contains(script, []byte("paper-worker.js?v="+hex.EncodeToString(workerHash[:]))) {
		t.Fatal("controller has an outdated worker hash")
	}
	encoder, err := Read("assets/press-encoder.js")
	if err != nil {
		t.Fatal(err)
	}
	encoderHash := sha256.Sum256(bytes.ReplaceAll(encoder, []byte("\r\n"), []byte("\n")))
	if !bytes.Contains(worker, []byte("press-encoder.js?v="+hex.EncodeToString(encoderHash[:]))) {
		t.Fatal("paper worker has an outdated print encoder hash")
	}
	loader, err := Read("assets/paper.js")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(script)
	expected := "paper-3d.js?v=" + hex.EncodeToString(sum[:])
	if !strings.Contains(string(loader), expected) {
		t.Fatalf("lazy Three.js loader has outdated hash: %s", expected)
	}
	if !bytes.Contains(loader, []byte("paper-worker.js?v="+hex.EncodeToString(workerHash[:]))) {
		t.Fatal("lazy loader must start the same worker as the controller")
	}
}

func TestNewsprintUsesPhysicalInkInsteadOfCSSGlyphPigment(t *testing.T) {
	ink, err := Read("assets/newsprint-ink.png")
	if err != nil {
		t.Fatal(err)
	}
	if len(ink) < 1000 || len(ink) > 250*1024 {
		t.Fatalf("unexpected pigment tile size: %d", len(ink))
	}
	page, err := Read("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(page, []byte("wt-physical-paper")) {
		t.Fatal("the printed report must not be duplicated as a showcase")
	}
	css, err := Read("assets/profile.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, stale := range [][]byte{[]byte("background-clip: text"), []byte("-webkit-text-fill-color: transparent"), []byte("wt-fold-capture")} {
		if bytes.Contains(css, stale) {
			t.Fatalf("CSS glyph pigment remains instead of physical UV ink: %s", stale)
		}
	}
	if !bytes.Contains(css, []byte(":root.wt-paper-folding .top-inner")) {
		t.Fatal("whole-document native interaction layer is missing")
	}
}

func TestNewsprintMaterialAssetsAreEmbedded(t *testing.T) {
	plate, err := Read("assets/newsprint-press.png")
	if err != nil {
		t.Fatal(err)
	}
	if len(plate) == 0 || len(plate) > 256*1024 {
		t.Fatalf("unexpected press plate size: %d", len(plate))
	}
	surface, err := Read("assets/newsprint-surface.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if len(surface) > 250*1024 {
		t.Fatalf("newsprint surface is %d bytes; want no more than 250 KiB", len(surface))
	}
	decoded, err := jpeg.Decode(bytes.NewReader(surface))
	if err != nil {
		t.Fatalf("decode newsprint surface: %v", err)
	}
	if got := decoded.Bounds().Dx(); got != 1280 {
		t.Fatalf("surface width=%d want 1280", got)
	}
	if got := decoded.Bounds().Dy(); got != 798 {
		t.Fatalf("surface height=%d want 798", got)
	}
	if _, ok := decoded.(*image.YCbCr); !ok {
		t.Fatalf("surface must be a JPEG, got %T", decoded)
	}

	for _, stale := range []string{"assets/newsprint-fiber.svg", "assets/newsprint-fiber-b.svg", "assets/newsprint-surface.png", "assets/newsprint-folds.svg"} {
		if _, err := Read(stale); err == nil {
			t.Fatalf("stale newsprint asset still embedded: %s", stale)
		}
	}
}

func TestNewsprintDoesNotRewriteOtherPalettesOrIntensity(t *testing.T) {
	css, err := Read("assets/profile.css")
	if err != nil {
		t.Fatal(err)
	}
	s := string(css)
	for _, want := range []string{
		`--data-accent: #ffd700;`,
		`--theme-label: #0969da;`,
		`--data-accent: #c2185b;`,
		`--theme-label: #c2185b;`,
		`background-size: 560px auto;`,
		`./newsprint-surface.jpg`,
		`--page: #f7f6f1;`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("stylesheet missing %q", want)
		}
	}
	for _, bad := range []string{"background-size: 100% 100%", "newsprint-folds.svg", "newsprint-fiber.svg", "--paper-crease", "WebGL", "three.js", "feTurbulence"} {
		if strings.Contains(s, bad) {
			t.Fatalf("stylesheet contains forbidden %q", bad)
		}
	}

	js, err := Read("assets/profile.js")
	if err != nil {
		t.Fatal(err)
	}
	script := string(js)
	if !strings.Contains(script, "const ABSOLUTE_TOKEN_CAP = 1_000_000_000") {
		t.Fatal("absolute token cap changed")
	}
	if !strings.Contains(script, "return Math.sqrt(Math.min(Math.max(Number(value) || 0, 0) / ABSOLUTE_TOKEN_CAP, 1));") {
		t.Fatal("absolute token intensity formula changed")
	}
	for _, bad := range []string{"WebGL", "webgl", "three.js", "THREE.", "fragmentShader"} {
		if strings.Contains(script, bad) {
			t.Fatalf("profile script contains runtime shader dependency %q", bad)
		}
	}
}
