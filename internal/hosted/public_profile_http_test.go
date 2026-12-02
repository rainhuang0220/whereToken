package hosted

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rainhuang0220/whereToken/internal/event"
	"github.com/rainhuang0220/whereToken/internal/publicprofile"
)

const publishReadme = `<p align="center">
  <a href="https://rainhuang0220.github.io/whereToken/profile/">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://rainhuang0220.github.io/whereToken/profile/preview-dark.svg?v=15c96d356fc90d8073524036f29bef83ef236f76f7b02a11e862b9cbb4c52e62-2f221b6893380bf9ebaecd0cce4fe8bf2abea777805c8dac1c88d9d34c4245cc">
      <source media="(prefers-color-scheme: light)" srcset="https://rainhuang0220.github.io/whereToken/profile/preview-light.svg?v=15c96d356fc90d8073524036f29bef83ef236f76f7b02a11e862b9cbb4c52e62-2f221b6893380bf9ebaecd0cce4fe8bf2abea777805c8dac1c88d9d34c4245cc">
      <img src="https://rainhuang0220.github.io/whereToken/profile/preview-light.svg?v=15c96d356fc90d8073524036f29bef83ef236f76f7b02a11e862b9cbb4c52e62-2f221b6893380bf9ebaecd0cce4fe8bf2abea777805c8dac1c88d9d34c4245cc" width="800" alt="Coding activity snapshot">
    </picture>
  </a>
</p>
keep-this-line
<img src="https://github.com/rainhuang0220.png" alt="portrait">
`

type memGit struct {
	mu          sync.Mutex
	files       map[string]memGitFile
	puts        int
	authorEmail string
	failReadme  int
	conflict    int
	failPath    string
	paths       []string
}

type memGitFile struct {
	SHA  string
	Body []byte
}

func newMemGit(readme string) *memGit {
	g := &memGit{files: map[string]memGitFile{}}
	body := []byte(readme)
	g.files["rainhuang0220/rainhuang0220\nREADME.md"] = memGitFile{SHA: memDigest(body), Body: body}
	return g
}

func memDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (g *memGit) GetFile(_ context.Context, repo, path, _ string) (ContentFile, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	file, ok := g.files[repo+"\n"+path]
	if !ok {
		return ContentFile{}, ErrGitMissing
	}
	return ContentFile{SHA: file.SHA, Content: append([]byte(nil), file.Body...)}, nil
}

func (g *memGit) PutFile(_ context.Context, repo, path, branch, message string, content []byte, expectedSHA string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if branch != "main" {
		return "", ErrGitConflict
	}
	if strings.Contains(message, "force") {
		return "", ErrGitConflict
	}
	g.puts++
	g.paths = append(g.paths, path)
	key := repo + "\n" + path
	cur, ok := g.files[key]
	if expectedSHA == "" {
		if ok {
			return "", ErrGitConflict
		}
	} else if !ok || cur.SHA != expectedSHA {
		return "", ErrGitConflict
	}
	if path == "README.md" && g.conflict > 0 {
		g.conflict--
		return "", ErrGitConflict
	}
	if path == "README.md" && g.failReadme > 0 {
		g.failReadme--
		return "", io.EOF
	}
	if g.failPath != "" && path == g.failPath {
		g.failPath = ""
		return "", io.EOF
	}
	if repo != "rainhuang0220/rainhuang0220" || (path != "README.md" && path != "wheretoken/preview-light.svg" && path != "wheretoken/preview-dark.svg") {
		return "", ErrGitConflict
	}
	next := memGitFile{SHA: memDigest(content), Body: append([]byte(nil), content...)}
	g.files[key] = next
	return next.SHA, nil
}

func (g *memGit) CommitFiles(_ context.Context, repo, branch, message string, files []CommitFile, author *CommitIdentity) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if branch != "main" || strings.Contains(message, "force") || len(files) == 0 {
		return "", ErrGitConflict
	}
	staged := map[string]memGitFile{}
	for _, file := range files {
		if repo != "rainhuang0220/rainhuang0220" || (file.Path != "README.md" && file.Path != "wheretoken/preview-light.svg" && file.Path != "wheretoken/preview-dark.svg") {
			return "", ErrGitConflict
		}
		if g.failPath != "" && file.Path == g.failPath {
			g.failPath = ""
			return "", io.EOF
		}
		if file.Path == "README.md" && g.conflict > 0 {
			g.conflict--
			return "", ErrGitConflict
		}
		if file.Path == "README.md" && g.failReadme > 0 {
			g.failReadme--
			return "", io.EOF
		}
		key := repo + "\n" + file.Path
		cur, ok := g.files[key]
		if file.ExpectedSHA == "" {
			if ok {
				return "", ErrGitConflict
			}
		} else if !ok || cur.SHA != file.ExpectedSHA {
			return "", ErrGitConflict
		}
		staged[key] = memGitFile{SHA: memDigest(file.Content), Body: append([]byte(nil), file.Content...)}
	}
	same := true
	for key, file := range staged {
		cur, ok := g.files[key]
		if !ok || !bytes.Equal(cur.Body, file.Body) {
			same = false
			break
		}
	}
	if same {
		sum := sha256.Sum256([]byte("unchanged"))
		return hex.EncodeToString(sum[:]), nil
	}
	for key, file := range staged {
		g.files[key] = file
	}
	g.puts += len(files)
	for _, file := range files {
		g.paths = append(g.paths, file.Path)
	}
	if author != nil {
		g.authorEmail = author.Email
	}
	sum := sha256.Sum256([]byte(message + strings.Join(g.paths, "\n")))
	return hex.EncodeToString(sum[:]), nil
}

func TestMemGitCommitFilesWritesEveryPathOrNone(t *testing.T) {
	g := newMemGit("hello\n")
	readmeSHA := g.files["rainhuang0220/rainhuang0220\nREADME.md"].SHA
	g.failPath = "wheretoken/preview-light.svg"
	_, err := g.CommitFiles(context.Background(), "rainhuang0220/rainhuang0220", "main", "whereToken: update public profile preview", []CommitFile{
		{Path: "wheretoken/preview-light.svg", Content: []byte("<svg></svg>")},
		{Path: "README.md", Content: []byte("changed\n"), ExpectedSHA: readmeSHA},
	}, nil)
	if err == nil {
		t.Fatal("light failure returned success")
	}
	if g.readme() != "hello\n" {
		t.Fatal("failed commit changed the README")
	}
	if _, ok := g.files["rainhuang0220/rainhuang0220\nwheretoken/preview-light.svg"]; ok {
		t.Fatal("failed commit created the preview")
	}
	if _, err := g.CommitFiles(context.Background(), "rainhuang0220/rainhuang0220", "main", "whereToken: update public profile preview", []CommitFile{
		{Path: "wheretoken/preview-light.svg", Content: []byte("<svg></svg>")},
		{Path: "wheretoken/preview-dark.svg", Content: []byte("<svg></svg>")},
		{Path: "README.md", Content: []byte("changed\n"), ExpectedSHA: readmeSHA},
	}, &CommitIdentity{Name: "ada", Email: "1+ada@users.noreply.github.com"}); err != nil {
		t.Fatal(err)
	}
	if g.puts != 3 || g.authorEmail != "1+ada@users.noreply.github.com" || g.readme() != "changed\n" {
		t.Fatalf("puts %d author %s readme %q", g.puts, g.authorEmail, g.readme())
	}
}

func (g *memGit) readme() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return string(g.files["rainhuang0220/rainhuang0220\nREADME.md"].Body)
}

func publishOptions(st *Store, git ContentsClient) MuxOptions {
	return MuxOptions{
		Version: "0.7.4",
		Store:   st,
		Config: Config{
			Listen:             "127.0.0.1:0",
			GitHubClientID:     "cid",
			GitHubClientSecret: "csecret",
			PublicURL:          "https://wheretoken.plainlist.space",
			CookieSecure:       false,
			Publish: ProfilePublish{
				AppID:          "1",
				InstallationID: "1",
				PrivateKeyPEM:  []byte("configured"),
				Repo:           "rainhuang0220/rainhuang0220",
				Branch:         "main",
				ReadmePath:     "README.md",
				PreviewDir:     "wheretoken",
				Origins:        []string{"https://rainhuang0220.github.io"},
			},
		},
		Contents: git,
		Now:      time.Now,
		Log:      log.New(io.Discard, "", 0),
	}
}

func publishMux(t *testing.T, git ContentsClient) http.Handler {
	t.Helper()
	return NewMux(publishOptions(readyStore(t), git))
}

func seedOwner(t *testing.T) (string, string, string) {
	t.Helper()
	st := readyStore(t)
	ctx := context.Background()
	user, err := st.UpsertGitHubUser(ctx, GitHubIdentity{ID: 4242, Login: "rainhuang0220", AvatarURL: "https://avatars.githubusercontent.com/u/4242"})
	if err != nil {
		t.Fatal(err)
	}
	// readyStore is one MySQL for the package and this login is always
	// github id 4242. An earlier test's README stamp or as_of_date must
	// not leak into the next PUT.
	clearOwnerPublication(t, user.Login)
	_, deviceToken, err := st.InsertDevice(ctx, user.ID, DeviceMeta{OS: "darwin", Arch: "arm64", ClientVersion: "test", Label: "test"})
	if err != nil {
		t.Fatal(err)
	}
	session, csrf, _, err := st.CreateProfileSession(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	return deviceToken, session, csrf
}

func testProjection(t *testing.T) []byte {
	t.Helper()
	now := time.Date(2026, 9, 15, 9, 33, 58, 0, time.UTC)
	snap, err := publicprofile.Build(publicprofile.Input{
		Now: now, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", now.Add(-time.Hour), 2_500_000)},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := publicprofile.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestPublicProfileSyncPublishAndRetry(t *testing.T) {
	git := newMemGit(publishReadme)
	h := publishMux(t, git)
	device, session, csrf := seedOwner(t)
	raw := testProjection(t)
	var snap publicprofile.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}

	bad := httptest.NewRequest(http.MethodPut, "/api/v1/sync/public-profile", bytes.NewReader([]byte(`{"access_token":"secret","schema":"wheretoken.public-profile"}`)))
	bad.Header.Set("Authorization", "Bearer "+device)
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("private upload %d %s", badRec.Code, badRec.Body.String())
	}

	anon := httptest.NewRequest(http.MethodPut, "/api/v1/sync/public-profile", bytes.NewReader(raw))
	anonRec := httptest.NewRecorder()
	h.ServeHTTP(anonRec, anon)
	if anonRec.Code != http.StatusUnauthorized {
		t.Fatalf("anon sync %d", anonRec.Code)
	}

	put := httptest.NewRequest(http.MethodPut, "/api/v1/sync/public-profile", bytes.NewReader(raw))
	put.Header.Set("Authorization", "Bearer "+device)
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, put)
	if putRec.Code != http.StatusOK {
		t.Fatalf("sync %d %s", putRec.Code, putRec.Body.String())
	}
	var synced map[string]any
	_ = json.Unmarshal(putRec.Body.Bytes(), &synced)
	if synced["snapshot_id"] != snap.SnapshotID {
		t.Fatalf("synced id %+v", synced)
	}

	got := httptest.NewRequest(http.MethodGet, "/api/v1/public-profile/rainhuang0220", nil)
	gotRec := httptest.NewRecorder()
	h.ServeHTTP(gotRec, got)
	if gotRec.Code != http.StatusOK {
		t.Fatalf("get %d %s", gotRec.Code, gotRec.Body.String())
	}
	body := gotRec.Body.String()
	for _, forbidden := range []string{"access_token", "device_token", "/Users/", "source_hmac", "wtd_1", "README.md", "rainhuang0220/rainhuang0220"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("public body contains %q", forbidden)
		}
	}
	var envelope map[string]any
	if err := json.Unmarshal(gotRec.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope["schema"] != publicprofile.LiveSchema || envelope["data_revision"] != snap.SnapshotID {
		t.Fatalf("envelope %+v", envelope)
	}
	fresh := envelope["freshness"].(map[string]any)
	if fresh["mode"] != publicprofile.FreshnessMode || fresh["source"] != "hosted" {
		t.Fatalf("freshness %+v", fresh)
	}

	putsBeforeReject := git.puts
	noCSRF := publishRequestTo(t, h, session, "", "cobalt", true, "")
	if noCSRF.Code != http.StatusForbidden {
		t.Fatalf("csrf %d %s", noCSRF.Code, noCSRF.Body.String())
	}
	withPath := publishRequestTo(t, h, session, csrf, "cobalt", true, `,"path":"README.md","repo":"evil/evil","branch":"dev"}`)
	if withPath.Code != http.StatusBadRequest {
		t.Fatalf("path %d %s", withPath.Code, withPath.Body.String())
	}
	if git.puts != putsBeforeReject {
		t.Fatalf("rejected request wrote files %d -> %d", putsBeforeReject, git.puts)
	}

	st := readyStore(t)
	otherUser, err := st.UpsertGitHubUser(context.Background(), GitHubIdentity{ID: 777001, Login: "otherperson"})
	if err != nil {
		t.Fatal(err)
	}
	otherToken, otherCSRF, _, err := st.CreateProfileSession(context.Background(), otherUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	denied := publishRequestTo(t, h, otherToken, otherCSRF, "magenta", true, "")
	if denied.Code != http.StatusForbidden {
		t.Fatalf("non-owner %d %s", denied.Code, denied.Body.String())
	}
	if git.puts != putsBeforeReject {
		t.Fatal("non-owner wrote")
	}

	git.failReadme = 1
	first := publishRequestTo(t, h, session, csrf, "cobalt", true, "")
	if first.Code != http.StatusConflict {
		t.Fatalf("partial %d %s", first.Code, first.Body.String())
	}
	var job map[string]any
	_ = json.Unmarshal(first.Body.Bytes(), &job)
	if job["phase"] != phasePartialFailure || job["retry_readme"] != true {
		t.Fatalf("job %+v", job)
	}
	if job["snapshot_id"] != snap.SnapshotID {
		t.Fatalf("theme changed snapshot %v", job["snapshot_id"])
	}
	if strings.Contains(git.readme(), "cobalt") && !strings.Contains(git.readme(), "keep-this-line") {
		t.Fatal("partial write lost the readme")
	}

	retryReq := httptest.NewRequest(http.MethodPost, "/api/v1/public-profile/rainhuang0220/jobs/"+job["id"].(string)+"/retry", strings.NewReader(`{"confirm":true}`))
	retryReq.Header.Set("Authorization", "Bearer "+session)
	retryReq.Header.Set("X-CSRF-Token", csrf)
	retryRec := httptest.NewRecorder()
	h.ServeHTTP(retryRec, retryReq)
	if retryRec.Code != http.StatusOK {
		t.Fatalf("retry %d %s", retryRec.Code, retryRec.Body.String())
	}
	var retried map[string]any
	_ = json.Unmarshal(retryRec.Body.Bytes(), &retried)
	if retried["result"] != "published" || retried["snapshot_id"] != snap.SnapshotID {
		t.Fatalf("retry job %+v", retried)
	}
	readme := git.readme()
	if !strings.Contains(readme, "keep-this-line") || !strings.Contains(readme, "rainhuang0220.png") {
		t.Fatalf("readme lost content\n%s", readme)
	}
	if !strings.Contains(readme, "raw.githubusercontent.com/rainhuang0220/rainhuang0220/main/wheretoken/preview-light.svg?v=") {
		t.Fatalf("readme preview\n%s", readme)
	}
	alt, err := publicprofile.ReadmeAlt(publicprofile.ReadmeFacts{
		TotalDisplay: snap.Periods.All.Totals.Total.Display,
		DataStatus:   snap.DataStatus,
		AsOfDate:     snap.AsOfDate,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readme, `alt="`+alt+`"`) || !strings.Contains(readme, `alt="portrait"`) {
		t.Fatalf("readme alt\n%s", readme)
	}
	if strings.Contains(readme, "0 measured") || strings.Contains(readme, "0.00") {
		t.Fatal("missing usage was written as zero")
	}
	puts := git.puts
	again := publishRequestTo(t, h, session, csrf, "cobalt", true, "")
	if again.Code != http.StatusOK {
		t.Fatalf("again %d %s", again.Code, again.Body.String())
	}
	var idem map[string]any
	_ = json.Unmarshal(again.Body.Bytes(), &idem)
	if idem["result"] != resultAlreadyPublished {
		t.Fatalf("idempotent %+v", idem)
	}
	if git.puts != puts {
		t.Fatalf("already published wrote files %d -> %d", puts, git.puts)
	}

	stored, err := readyStore(t).UserByLogin(context.Background(), "rainhuang0220")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := readyStore(t).Projection(context.Background(), stored.ID)
	if err != nil {
		t.Fatal(err)
	}
	if proj.SnapshotID != snap.SnapshotID {
		t.Fatalf("projection id changed %s", proj.SnapshotID)
	}
	for _, path := range git.paths {
		if path != "README.md" && path != "wheretoken/preview-light.svg" && path != "wheretoken/preview-dark.svg" {
			t.Fatalf("unexpected path %s", path)
		}
	}
}

func TestPublishedSurfacesShareOneSnapshot(t *testing.T) {
	git := newMemGit(publishReadme)
	h := publishMux(t, git)
	device, session, csrf := seedOwner(t)
	now := time.Date(2026, 9, 24, 3, 0, 0, 0, time.UTC)
	proj := mustProjection(t, publicprofile.Input{
		Now: now, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{
			authEvent("claude", "anthropic", now.Add(-2*time.Hour), 1000),
			authEvent("cursor", "cursor", now.Add(-time.Hour), 5000),
		},
	})
	putProjection(t, h, device, proj.raw)
	beforeReadme := git.readme()
	beforeLight := append([]byte(nil), git.file("wheretoken/preview-light.svg")...)
	beforeDark := append([]byte(nil), git.file("wheretoken/preview-dark.svg")...)
	puts := git.puts

	git.failPath = "wheretoken/preview-light.svg"
	failed := publishRequestTo(t, h, session, csrf, "cobalt", true, "")
	if failed.Code != http.StatusConflict {
		t.Fatalf("svg failure status %d %s", failed.Code, failed.Body.String())
	}
	var failedJob map[string]any
	if err := json.Unmarshal(failed.Body.Bytes(), &failedJob); err != nil {
		t.Fatal(err)
	}
	if failedJob["phase"] == phasePublished || failedJob["result"] == "published" || failedJob["result"] == resultAlreadyPublished {
		t.Fatalf("svg failure reported success: %+v", failedJob)
	}
	if git.readme() != beforeReadme {
		t.Fatal("failed svg write updated the README")
	}
	if !bytes.Equal(git.file("wheretoken/preview-light.svg"), beforeLight) || !bytes.Equal(git.file("wheretoken/preview-dark.svg"), beforeDark) {
		t.Fatal("failed svg write changed the committed previews")
	}

	retryReq := httptest.NewRequest(http.MethodPost, "/api/v1/public-profile/rainhuang0220/jobs/"+failedJob["id"].(string)+"/retry", strings.NewReader(`{"confirm":true}`))
	retryReq.Header.Set("Authorization", "Bearer "+session)
	retryReq.Header.Set("X-CSRF-Token", csrf)
	retryRec := httptest.NewRecorder()
	h.ServeHTTP(retryRec, retryReq)
	if retryRec.Code != http.StatusOK {
		t.Fatalf("retry %d %s", retryRec.Code, retryRec.Body.String())
	}
	var published map[string]any
	if err := json.Unmarshal(retryRec.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	if published["result"] != "published" || published["snapshot_id"] != proj.snap.SnapshotID {
		t.Fatalf("retry job %+v", published)
	}

	puts = git.puts
	againRetry := httptest.NewRequest(http.MethodPost, "/api/v1/public-profile/rainhuang0220/jobs/"+failedJob["id"].(string)+"/retry", strings.NewReader(`{"confirm":true}`))
	againRetry.Header.Set("Authorization", "Bearer "+session)
	againRetry.Header.Set("X-CSRF-Token", csrf)
	againRec := httptest.NewRecorder()
	h.ServeHTTP(againRec, againRetry)
	if againRec.Code != http.StatusConflict || !strings.Contains(againRec.Body.String(), "not retryable") {
		t.Fatalf("second retry %d %s", againRec.Code, againRec.Body.String())
	}
	if git.puts != puts {
		t.Fatal("retry of a finished job wrote files")
	}

	puts = git.puts
	second := publishRequestTo(t, h, session, csrf, "cobalt", true, "")
	if second.Code != http.StatusOK {
		t.Fatalf("second publish %d %s", second.Code, second.Body.String())
	}
	var idem map[string]any
	if err := json.Unmarshal(second.Body.Bytes(), &idem); err != nil {
		t.Fatal(err)
	}
	if idem["result"] != resultAlreadyPublished || idem["snapshot_id"] != proj.snap.SnapshotID {
		t.Fatalf("second publish %+v", idem)
	}
	if git.puts != puts {
		t.Fatalf("already published wrote %d files", git.puts-puts)
	}

	bad := httptest.NewRequest(http.MethodPut, "/api/v1/sync/public-profile", strings.NewReader(`{"schema":"wheretoken.public-profile"}`))
	bad.Header.Set("Authorization", "Bearer "+device)
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("bad sync %d", badRec.Code)
	}
	if publicSnapshotID(t, h, "rainhuang0220") != proj.snap.SnapshotID {
		t.Fatal("failed sync replaced the last good snapshot")
	}

	gotReq := httptest.NewRequest(http.MethodGet, "/api/v1/public-profile/rainhuang0220", nil)
	gotRec := httptest.NewRecorder()
	h.ServeHTTP(gotRec, gotReq)
	var envelope struct {
		DataRevision string                 `json:"data_revision"`
		Asset        string                 `json:"asset_revision"`
		Snapshot     publicprofile.Snapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(gotRec.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.DataRevision != proj.snap.SnapshotID || envelope.Snapshot.SnapshotID != proj.snap.SnapshotID {
		t.Fatalf("api snapshot %s data %s", envelope.Snapshot.SnapshotID, envelope.DataRevision)
	}
	if envelope.Snapshot.GeneratedAt != proj.snap.GeneratedAt || envelope.Snapshot.AsOfDate != proj.snap.AsOfDate {
		t.Fatalf("timestamp generated %s/%s as_of %s/%s", envelope.Snapshot.GeneratedAt, proj.snap.GeneratedAt, envelope.Snapshot.AsOfDate, proj.snap.AsOfDate)
	}
	if envelope.Snapshot.Periods.All.Totals.Total.Display != proj.snap.Periods.All.Totals.Total.Display {
		t.Fatal("api total changed")
	}
	light := getPreview(t, h, "preview-light.svg")
	dark := getPreview(t, h, "preview-dark.svg")
	if !bytes.Equal(light, git.file("wheretoken/preview-light.svg")) || !bytes.Equal(dark, git.file("wheretoken/preview-dark.svg")) {
		t.Fatal("api previews differ from the files written to git")
	}
	for _, svg := range [][]byte{light, dark} {
		if !bytes.Contains(svg, []byte("<metadata id=\"wheretoken-snapshot-id\">"+proj.snap.SnapshotID+"</metadata>")) {
			t.Fatal("preview metadata snapshot differs")
		}
		if !bytes.Contains(svg, []byte("through "+proj.snap.AsOfDate)) {
			t.Fatal("preview date differs from the snapshot")
		}
	}
	key, err := publicprofile.CacheKey(proj.snap.SnapshotID, envelope.Asset)
	if err != nil {
		t.Fatal(err)
	}
	readme := git.readme()
	if strings.Count(readme, "?v="+key) != 3 {
		t.Fatalf("readme cache key count for %s\n%s", key, readme)
	}
	if strings.Contains(readme, "15c96d356fc90d8073524036f29bef83ef236f76f7b02a11e862b9cbb4c52e62-2f221b6893380bf9ebaecd0cce4fe8bf2abea777805c8dac1c88d9d34c4245cc") {
		t.Fatal("readme kept the previous cache key")
	}
	alt, err := publicprofile.ReadmeAlt(publicprofile.ReadmeFacts{
		TotalDisplay: proj.snap.Periods.All.Totals.Total.Display,
		DataStatus:   proj.snap.DataStatus,
		AsOfDate:     proj.snap.AsOfDate,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readme, `alt="`+alt+`"`) || !strings.Contains(alt, proj.snap.Periods.All.Totals.Total.Display) {
		t.Fatalf("readme total/date alt %q\n%s", alt, readme)
	}
}

func getPreview(t *testing.T, h http.Handler, name string) []byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/public-profile/rainhuang0220/"+name, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview %s %d", name, rec.Code)
	}
	return rec.Body.Bytes()
}

func TestFailedPreviewUploadDoesNotPromotePalette(t *testing.T) {
	const login = "rainhuang0220"
	git := newMemGit(publishReadme)
	h := publishMux(t, git)
	device, session, csrf := seedOwner(t)
	clearOwnerPublication(t, login)
	t.Cleanup(func() { clearOwnerPublication(t, login) })
	now := time.Date(2026, 9, 24, 4, 0, 0, 0, time.UTC)
	proj := mustProjection(t, publicprofile.Input{
		Now: now, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{
			authEvent("claude", "anthropic", now.Add(-time.Hour), 4000),
		},
	})
	synced := putProjection(t, h, device, proj.raw)
	if synced["snapshot_id"] != proj.snap.SnapshotID || synced["kept"] == "previous" {
		t.Fatalf("sync did not store this snapshot: %+v", synced)
	}
	first := publishAs(t, h, login, session, csrf, "cobalt")
	if first.Code != http.StatusOK {
		t.Fatalf("cobalt %d %s", first.Code, first.Body.String())
	}
	if palette, id := publishedPalette(t, h, login); palette != "cobalt" || id != proj.snap.SnapshotID {
		t.Fatalf("promoted palette %s snapshot %s", palette, id)
	}
	readme := git.readme()
	light := append([]byte(nil), git.file("wheretoken/preview-light.svg")...)
	dark := append([]byte(nil), git.file("wheretoken/preview-dark.svg")...)
	puts := git.puts

	git.failPath = "wheretoken/preview-light.svg"
	failed := publishAs(t, h, login, session, csrf, "magenta")
	if failed.Code != http.StatusConflict {
		t.Fatalf("svg failure %d %s", failed.Code, failed.Body.String())
	}
	var job map[string]any
	if err := json.Unmarshal(failed.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if job["phase"] == phasePublished || job["result"] == "published" || job["result"] == resultAlreadyPublished {
		t.Fatalf("failed upload reported success: %+v", job)
	}
	if job["retry_readme"] != true {
		t.Fatalf("retry was not preserved: %+v", job)
	}
	if palette, id := publishedPalette(t, h, login); palette != "cobalt" || id != proj.snap.SnapshotID {
		t.Fatalf("api promoted magenta before github verified it: palette %s snapshot %s", palette, id)
	}
	if git.readme() != readme || !bytes.Equal(git.file("wheretoken/preview-light.svg"), light) || !bytes.Equal(git.file("wheretoken/preview-dark.svg"), dark) {
		t.Fatal("failed svg upload changed the published github files")
	}
	if !bytes.Equal(previewBody(t, h, login, "preview-light.svg"), light) || !bytes.Equal(previewBody(t, h, login, "preview-dark.svg"), dark) {
		t.Fatal("hosted previews moved ahead of the github files")
	}

	retry := httptest.NewRequest(http.MethodPost, "/api/v1/public-profile/"+login+"/jobs/"+job["id"].(string)+"/retry", strings.NewReader(`{"confirm":true}`))
	retry.Header.Set("Authorization", "Bearer "+session)
	retry.Header.Set("X-CSRF-Token", csrf)
	retryRec := httptest.NewRecorder()
	h.ServeHTTP(retryRec, retry)
	if retryRec.Code != http.StatusOK {
		t.Fatalf("retry %d %s", retryRec.Code, retryRec.Body.String())
	}
	var retried map[string]any
	if err := json.Unmarshal(retryRec.Body.Bytes(), &retried); err != nil {
		t.Fatal(err)
	}
	if retried["result"] != "published" || retried["snapshot_id"] != proj.snap.SnapshotID {
		t.Fatalf("retry job %+v", retried)
	}
	if palette, _ := publishedPalette(t, h, login); palette != "magenta" {
		t.Fatalf("retry did not promote magenta, palette %s", palette)
	}
	if git.readme() == readme || bytes.Equal(git.file("wheretoken/preview-light.svg"), light) {
		t.Fatal("retry left the previous palette on github")
	}
	if !bytes.Equal(previewBody(t, h, login, "preview-light.svg"), git.file("wheretoken/preview-light.svg")) {
		t.Fatal("promoted preview does not match github")
	}
	puts = git.puts
	again := publishAs(t, h, login, session, csrf, "magenta")
	if again.Code != http.StatusOK {
		t.Fatalf("again %d %s", again.Code, again.Body.String())
	}
	var idem map[string]any
	if err := json.Unmarshal(again.Body.Bytes(), &idem); err != nil {
		t.Fatal(err)
	}
	if idem["result"] != resultAlreadyPublished || git.puts != puts {
		t.Fatalf("second magenta publish %+v puts %d -> %d", idem, puts, git.puts)
	}
}

func clearOwnerPublication(t *testing.T, login string) {
	t.Helper()
	st := readyStore(t)
	user, err := st.UserByLogin(context.Background(), login)
	if err != nil {
		return
	}
	for _, query := range []string{
		`DELETE FROM public_projections WHERE user_id=?`,
		`DELETE FROM public_presentations WHERE user_id=?`,
		`DELETE FROM publish_jobs WHERE user_id=?`,
	} {
		if _, err := st.db.ExecContext(context.Background(), query, user.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func publishAs(t *testing.T, h http.Handler, login, session, csrf, palette string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/public-profile/"+login+"/publish", strings.NewReader(`{"palette":"`+palette+`","confirm":true}`))
	req.Header.Set("Authorization", "Bearer "+session)
	req.Header.Set("X-CSRF-Token", csrf)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func previewBody(t *testing.T, h http.Handler, login, name string) []byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/public-profile/"+login+"/"+name, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview %s %d %s", name, rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func publishedPalette(t *testing.T, h http.Handler, login string) (string, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/public-profile/"+login, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		DataRevision string `json:"data_revision"`
		Presentation struct {
			Palette string `json:"public_palette"`
		} `json:"presentation"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Presentation.Palette, body.DataRevision
}

func TestPublicProfileRemoteConflictDoesNotOverwrite(t *testing.T) {
	git := newMemGit(publishReadme)
	h := publishMux(t, git)
	device, session, csrf := seedOwner(t)
	raw := testProjection(t)
	put := httptest.NewRequest(http.MethodPut, "/api/v1/sync/public-profile", bytes.NewReader(raw))
	put.Header.Set("Authorization", "Bearer "+device)
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, put)
	if putRec.Code != http.StatusOK {
		t.Fatalf("sync %d %s", putRec.Code, putRec.Body.String())
	}
	var synced map[string]any
	if err := json.Unmarshal(putRec.Body.Bytes(), &synced); err != nil {
		t.Fatal(err)
	}
	// The first accepted snapshot materializes the README. Arm the conflict
	// on the later palette publish, which is the write that must not overwrite.
	if synced["ok"] != true || synced["readme"] != "materialized" {
		t.Fatalf("sync %+v", synced)
	}
	before := git.readme()
	if before == publishReadme {
		t.Fatal("sync left the README unmaterialized")
	}
	git.conflict = 1
	rec := publishRequestTo(t, h, session, csrf, "magenta", true, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("conflict %d %s", rec.Code, rec.Body.String())
	}
	var job map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if job["phase"] != phaseConflict || job["retry_readme"] != true || job["error"] != "remote content changed" || job["result"] == "published" || job["phase"] == phasePublished {
		t.Fatalf("phase %+v", job)
	}
	if git.conflict != 0 {
		t.Fatal("publish did not hit the remote conflict")
	}
	if git.readme() != before {
		t.Fatal("conflict overwrote the readme")
	}
	if palette, _ := publishedPalette(t, h, "rainhuang0220"); palette != publicprofile.DefaultPalette {
		t.Fatalf("conflict promoted %s", palette)
	}
}

func TestUsageMaterializeConflictLeavesReadmeFailed(t *testing.T) {
	git := newMemGit(publishReadme)
	git.conflict = 1
	st := readyStore(t)
	h := NewMux(publishOptions(st, git))
	device, _, _ := seedOwner(t)
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	proj := mustProjection(t, publicprofile.Input{
		Now: now, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{
			authEvent("claude", "anthropic", now.Add(-time.Hour), 8_000),
		},
	})
	got := putProjection(t, h, device, proj.raw)
	if got["ok"] != true || got["snapshot_id"] != proj.snap.SnapshotID || got["readme"] != "deferred" {
		t.Fatalf("sync %+v", got)
	}
	if git.conflict != 0 {
		t.Fatal("usage materialize did not hit the remote conflict")
	}
	if git.readme() != publishReadme {
		t.Fatal("conflict overwrote the README")
	}
	if publicSnapshotID(t, h, "rainhuang0220") != proj.snap.SnapshotID {
		t.Fatal("conflict rolled back the projection")
	}
	user, err := st.UserByLogin(context.Background(), "rainhuang0220")
	if err != nil {
		t.Fatal(err)
	}
	row, err := st.Projection(context.Background(), user.ID)
	if err != nil || row.SnapshotID != proj.snap.SnapshotID || row.DesiredSnapshotID != proj.snap.SnapshotID || row.ReadmeStatus != "failed" || row.ReadmeLastError != "conflict" {
		t.Fatalf("cursor %+v %v", row, err)
	}
	if strings.Contains(row.ReadmeLastError, "/") || strings.Contains(row.ReadmeLastError, "wtd_") {
		t.Fatalf("last_error %q", row.ReadmeLastError)
	}
	if _, err := st.Presentation(context.Background(), user.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("conflict stored a presentation: %v", err)
	}
	var phase, result, kind string
	if err := st.db.QueryRowContext(context.Background(), `SELECT phase, result_code, kind FROM publish_jobs WHERE user_id=? ORDER BY updated_at DESC LIMIT 1`, user.ID).Scan(&phase, &result, &kind); err != nil {
		t.Fatal(err)
	}
	if phase != phaseConflict || result == "published" || phase == phasePublished || kind != "usage" {
		t.Fatalf("job phase=%s result=%s kind=%s", phase, result, kind)
	}
	ids, err := st.DuePublicationUserIDs(context.Background(), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, id := range ids {
		if id == user.ID {
			seen = true
		}
	}
	if !seen {
		t.Fatal("conflict was not left failed for retry")
	}
	if palette, _ := publishedPalette(t, h, "rainhuang0220"); palette != publicprofile.DefaultPalette {
		t.Fatalf("conflict reported palette %s", palette)
	}
}

func TestOAuthReturnToProfileDropsGitHubToken(t *testing.T) {
	gh := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "access_token") {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"access_token":"gho_SHOULD_NOT_LEAK","token_type":"bearer"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":4242,"login":"rainhuang0220","avatar_url":"https://avatars.githubusercontent.com/u/4242"}`)
	})
	oauth := testMux(t, gh)
	start := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github?return_to="+url.QueryEscape("https://rainhuang0220.github.io/whereToken/profile/"), nil)
	startRec := httptest.NewRecorder()
	oauth.ServeHTTP(startRec, start)
	if startRec.Code != http.StatusFound {
		t.Fatalf("start %d %s", startRec.Code, startRec.Body.String())
	}
	loc := startRec.Header().Get("Location")
	if strings.Contains(loc, "scope=") && !strings.Contains(loc, "scope=&") && strings.Contains(loc, "scope=repo") {
		t.Fatalf("oauth requested repo scope: %s", loc)
	}
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	var stateCookie *http.Cookie
	for _, c := range startRec.Result().Cookies() {
		if c.Name == cookieOAuthState {
			stateCookie = c
		}
	}
	cb := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback?code=ok&state="+u.Query().Get("state"), nil)
	cb.AddCookie(stateCookie)
	for _, c := range startRec.Result().Cookies() {
		if c.Name == "wt_return" {
			cb.AddCookie(c)
		}
	}
	cbRec := httptest.NewRecorder()
	oauth.ServeHTTP(cbRec, cb)
	if cbRec.Code != http.StatusFound {
		t.Fatalf("callback %d %s", cbRec.Code, cbRec.Body.String())
	}
	next := cbRec.Header().Get("Location")
	if !strings.HasPrefix(next, "https://rainhuang0220.github.io/whereToken/profile/#wt_code=") {
		t.Fatalf("return %s", next)
	}
	if strings.Contains(next, "gho_") || strings.Contains(cbRec.Body.String(), "gho_") {
		t.Fatal("github token leaked")
	}
	code := strings.TrimPrefix(next, "https://rainhuang0220.github.io/whereToken/profile/#wt_code=")
	ex := httptest.NewRequest(http.MethodPost, "/api/v1/public-profile/session", strings.NewReader(`{"code":"`+code+`"}`))
	exRec := httptest.NewRecorder()
	oauth.ServeHTTP(exRec, ex)
	if exRec.Code != http.StatusOK {
		t.Fatalf("exchange %d %s", exRec.Code, exRec.Body.String())
	}
	if strings.Contains(exRec.Body.String(), "gho_") {
		t.Fatal("exchange returned a github token")
	}
	var sess map[string]string
	_ = json.Unmarshal(exRec.Body.Bytes(), &sess)
	if sess["login"] != "rainhuang0220" || !strings.HasPrefix(sess["token"], "wtp_1.") || sess["csrf"] == "" {
		t.Fatalf("session %+v", sess)
	}
	again := httptest.NewRequest(http.MethodPost, "/api/v1/public-profile/session", strings.NewReader(`{"code":"`+code+`"}`))
	againRec := httptest.NewRecorder()
	oauth.ServeHTTP(againRec, again)
	if againRec.Code != http.StatusUnauthorized {
		t.Fatalf("replay %d", againRec.Code)
	}
	bad := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github?return_to=https://evil.example/whereToken/profile/", nil)
	badRec := httptest.NewRecorder()
	oauth.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("open redirect %d", badRec.Code)
	}
}

func publishRequestTo(t *testing.T, h http.Handler, session, csrf, palette string, confirm bool, extra string) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"palette":"` + palette + `","confirm":` + boolJSON(confirm) + `}`
	if extra != "" {
		body = `{"palette":"` + palette + `","confirm":` + boolJSON(confirm) + extra
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/public-profile/rainhuang0220/publish", strings.NewReader(body))
	if session != "" {
		req.Header.Set("Authorization", "Bearer "+session)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPublicProjectionRejectsWeakerSnapshot(t *testing.T) {
	h := publishMux(t, newMemGit(publishReadme))
	token := seedLogin(t, 777001, "snapshot-guard")
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	complete := mustProjection(t, publicprofile.Input{
		Now: now, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{
			authEvent("claude", "anthropic", now.Add(-2*time.Hour), 1000),
			authEvent("cursor", "cursor", now.Add(-time.Hour), 5000),
		},
	})
	updated := mustProjection(t, publicprofile.Input{
		Now: now.Add(time.Minute), Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{
			authEvent("claude", "anthropic", now.Add(-2*time.Hour), 1100),
			authEvent("cursor", "cursor", now.Add(-time.Hour), 5200),
		},
	})
	putProjection(t, h, token, complete.raw)
	if got := publicSnapshotID(t, h, "snapshot-guard"); got != complete.snap.SnapshotID {
		t.Fatalf("stored %s", got)
	}
	putProjection(t, h, token, updated.raw)
	if got := publicSnapshotID(t, h, "snapshot-guard"); got != updated.snap.SnapshotID {
		t.Fatal("complete update did not replace the public snapshot")
	}
	partial := mustProjection(t, publicprofile.Input{
		Now: now.Add(2 * time.Minute), Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{
			{Source: "claude", Vendor: "anthropic", Timestamp: now.Add(-2 * time.Hour), Miss: 1000, Quality: event.QualityDegraded},
		},
	})
	if partial.snap.DataStatus != publicprofile.StatusPartial {
		t.Fatalf("partial status %s", partial.snap.DataStatus)
	}
	kept := putProjection(t, h, token, partial.raw)
	if kept["kept"] != "previous" || kept["snapshot_id"] != updated.snap.SnapshotID {
		t.Fatalf("downgrade response %+v", kept)
	}
	if got := publicSnapshotID(t, h, "snapshot-guard"); got != updated.snap.SnapshotID {
		t.Fatal("partial snapshot replaced a complete public projection")
	}
}

func TestPublicProjectionRestoresCoverageAndKeepsProviderHistory(t *testing.T) {
	h := publishMux(t, newMemGit(publishReadme))
	token := seedLogin(t, 777002, "coverage-guard")
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	partial := mustProjection(t, publicprofile.Input{
		Now: now, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{
			{Source: "claude", Vendor: "anthropic", Timestamp: now.Add(-time.Hour), Miss: 40, Quality: event.QualityDegraded},
		},
	})
	complete := mustProjection(t, publicprofile.Input{
		Now: now.Add(time.Minute), Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{
			authEvent("claude", "anthropic", now.Add(-time.Hour), 40),
			authEvent("cursor", "cursor", now.Add(-time.Hour), 80),
		},
	})
	putProjection(t, h, token, partial.raw)
	putProjection(t, h, token, complete.raw)
	if got := publicSnapshotID(t, h, "coverage-guard"); got != complete.snap.SnapshotID {
		t.Fatal("complete snapshot did not replace a partial projection")
	}

	history := mustProjection(t, publicprofile.Input{
		Now: now, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{
			authEvent("claude", "anthropic", now.Add(-2*time.Hour), 100),
			authEvent("cursor", "cursor", now.Add(-time.Hour), 900),
		},
	})
	failed := mustProjection(t, publicprofile.Input{
		Now: now.Add(time.Minute), Loc: time.UTC, Version: "test",
		Errors: []string{"cursor: upstream"},
		Events: []event.UsageEvent{
			authEvent("claude", "anthropic", now.Add(-2*time.Hour), 100),
			{
				Source: "cursor", Vendor: "cursor", RequestID: "cursor-local",
				Timestamp: now.Add(-time.Hour),
				Quality:   event.QualityDegraded, Derivation: event.DeriveRaw,
			},
		},
	})
	if failed.snap.DataStatus != publicprofile.StatusPartial {
		t.Fatalf("provider failure status %s", failed.snap.DataStatus)
	}
	cursor, ok := agentByID(failed.snap, "cursor")
	if !ok || cursor.Coverage.Reason != publicprofile.ReasonAPIFailed || cursor.Coverage.Tokens != publicprofile.StatusUnavailable {
		t.Fatalf("cursor failure was not visible: %+v", cursor.Coverage)
	}
	alt, err := publicprofile.ReadmeAlt(publicprofile.ReadmeFacts{
		TotalDisplay: failed.snap.Periods.All.Totals.Total.Display,
		DataStatus:   failed.snap.DataStatus,
		AsOfDate:     failed.snap.AsOfDate,
	})
	if err != nil || !strings.Contains(alt, "partial coverage") || !strings.Contains(alt, "September 23, 2026") {
		t.Fatalf("readme alt %q err=%v", alt, err)
	}
	token2 := seedLogin(t, 777003, "cursor-guard")
	putProjection(t, h, token2, history.raw)
	kept := putProjection(t, h, token2, failed.raw)
	if kept["kept"] != "previous" || publicSnapshotID(t, h, "cursor-guard") != history.snap.SnapshotID {
		t.Fatal("cursor API failure replaced measured public history")
	}
}

func TestPublishNewsprintAfterMagentaMatchesCommittedFiles(t *testing.T) {
	git := newMemGit(publishReadme)
	h := publishMux(t, git)
	_, session, csrf := seedOwner(t)
	proj := mustProjection(t, publicprofile.Input{
		Now: time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC), Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{
			authEvent("claude", "anthropic", time.Date(2026, 9, 23, 10, 0, 0, 0, time.UTC), 250),
		},
	})
	device := seedLogin(t, 4242, "rainhuang0220")
	putProjection(t, h, device, proj.raw)

	magenta := publishRequestTo(t, h, session, csrf, "magenta", true, "")
	if magenta.Code != http.StatusOK {
		t.Fatalf("magenta %d %s", magenta.Code, magenta.Body.String())
	}
	light := git.file("wheretoken/preview-light.svg")
	dark := git.file("wheretoken/preview-dark.svg")
	if bytes.Contains(light, []byte("newsprint-ink-")) || bytes.Contains(dark, []byte("newsprint-ink-")) {
		t.Fatal("magenta preview contained newsprint ink")
	}
	news := publishRequestTo(t, h, session, csrf, "newsprint", true, "")
	if news.Code != http.StatusOK {
		t.Fatalf("newsprint %d %s", news.Code, news.Body.String())
	}
	light = git.file("wheretoken/preview-light.svg")
	dark = git.file("wheretoken/preview-dark.svg")
	readme := git.readme()
	if !bytes.Contains(light, []byte("newsprint-ink-")) || !bytes.Contains(dark, []byte("newsprint-ink-")) {
		t.Fatal("newsprint publish did not commit newsprint ink")
	}
	if !strings.Contains(readme, "raw.githubusercontent.com/rainhuang0220/rainhuang0220/main/wheretoken/preview-light.svg?v=") {
		t.Fatalf("readme did not point at the newsprint revision\n%s", readme)
	}
	puts := git.puts
	fake := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><text>magenta</text></svg>`)
	git.replace("wheretoken/preview-light.svg", fake)
	git.replace("wheretoken/preview-dark.svg", fake)
	again := publishRequestTo(t, h, session, csrf, "newsprint", true, "")
	if again.Code != http.StatusOK {
		t.Fatalf("repair %d %s", again.Code, again.Body.String())
	}
	if git.puts == puts {
		t.Fatal("already-published skipped a magenta file while the request was newsprint")
	}
	if !bytes.Contains(git.file("wheretoken/preview-light.svg"), []byte("newsprint-ink-")) || !bytes.Contains(git.file("wheretoken/preview-dark.svg"), []byte("newsprint-ink-")) {
		t.Fatal("repair left a non-newsprint preview committed")
	}
}

func TestPublicProjectionMaterializesOnLocalDateChange(t *testing.T) {
	git := newMemGit(publishReadme)
	h := publishMux(t, git)
	device, session, csrf := seedOwner(t)
	day := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	first := mustProjection(t, publicprofile.Input{
		Now: day, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", day.Add(-time.Hour), 1_000_000)},
	})
	got := putProjection(t, h, device, first.raw)
	if got["readme"] != "materialized" || got["snapshot_id"] != first.snap.SnapshotID {
		t.Fatalf("first snapshot must materialize without a palette publish: %+v", got)
	}
	if publicSnapshotID(t, h, "rainhuang0220") != first.snap.SnapshotID {
		t.Fatal("accepted snapshot was not stored")
	}
	if !strings.Contains(git.readme(), "raw.githubusercontent.com/rainhuang0220/rainhuang0220/main/wheretoken/preview-light.svg?v=") {
		t.Fatalf("first README write did not happen\n%s", git.readme())
	}
	if rec := publishRequestTo(t, h, session, csrf, "cobalt", true, ""); rec.Code != http.StatusOK {
		t.Fatalf("palette %d %s", rec.Code, rec.Body.String())
	}
	puts := git.puts
	sameDay := mustProjection(t, publicprofile.Input{
		Now: day.Add(time.Minute), Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", day.Add(-time.Hour), 1_000_004)},
	})
	if publicprofile.DisplayChanged(publicprofile.TotalTokens(first.snap), publicprofile.TotalTokens(sameDay.snap)) {
		t.Fatal("fixture display changed on the same day")
	}
	small := putProjection(t, h, device, sameDay.raw)
	if small["readme"] != "coalesced" || git.puts != puts {
		t.Fatalf("same-day small delta readme=%v puts %d -> %d", small["readme"], puts, git.puts)
	}
	nextDay := mustProjection(t, publicprofile.Input{
		Now: day.Add(24 * time.Hour), Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", day.Add(-time.Hour), 1_000_004)},
	})
	if nextDay.snap.AsOfDate != "2026-09-25" || publicprofile.TotalTokens(nextDay.snap) != publicprofile.TotalTokens(sameDay.snap) {
		t.Fatalf("next as_of=%s totals %d %d", nextDay.snap.AsOfDate, publicprofile.TotalTokens(nextDay.snap), publicprofile.TotalTokens(sameDay.snap))
	}
	rolled := putProjection(t, h, device, nextDay.raw)
	if rolled["readme"] != "materialized" || git.puts == puts {
		st := readyStore(t)
		var phase, result, errText string
		_ = st.db.QueryRow(`SELECT phase, result_code, error_text FROM publish_jobs ORDER BY id DESC LIMIT 1`).Scan(&phase, &result, &errText)
		t.Fatalf("date change readme=%v puts %d -> %d job=%s/%s %s", rolled["readme"], puts, git.puts, phase, result, errText)
	}
}

func TestReadmeRetryAppliesWithoutAnotherPut(t *testing.T) {
	git := newMemGit(publishReadme)
	st := readyStore(t)
	opts := publishOptions(st, git)
	h := NewMux(opts)
	device, _, _ := seedOwner(t)
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	proj := mustProjection(t, publicprofile.Input{
		Now: now, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{
			authEvent("claude", "anthropic", now.Add(-time.Hour), 8_000),
		},
	})
	git.failPath = "wheretoken/preview-light.svg"
	got := putProjection(t, h, device, proj.raw)
	if got["snapshot_id"] != proj.snap.SnapshotID || got["readme"] != "deferred" {
		t.Fatalf("sync %+v", got)
	}
	if publicSnapshotID(t, h, "rainhuang0220") != proj.snap.SnapshotID {
		t.Fatal("failed README rolled back the projection")
	}
	if git.readme() != publishReadme {
		t.Fatal("failed README write changed README.md")
	}
	user, err := st.UserByLogin(context.Background(), "rainhuang0220")
	if err != nil {
		t.Fatal(err)
	}
	row, err := st.Projection(context.Background(), user.ID)
	if err != nil || row.SnapshotID != proj.snap.SnapshotID || row.DesiredSnapshotID != proj.snap.SnapshotID || row.ReadmeStatus != "failed" || row.ReadmeLastError != "github_write" {
		t.Fatalf("cursor %+v %v", row, err)
	}
	if strings.Contains(row.ReadmeLastError, "/") || strings.Contains(row.ReadmeLastError, "wtd_") {
		t.Fatalf("last_error %q", row.ReadmeLastError)
	}
	if pres, err := st.Presentation(context.Background(), user.ID); err == nil && pres.ReadmeMaterializedAt.Valid {
		t.Fatal("README was marked applied")
	}
	bad := httptest.NewRequest(http.MethodPut, "/api/v1/sync/public-profile", strings.NewReader(`{"schema":"nope"}`))
	bad.Header.Set("Authorization", "Bearer "+device)
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusBadRequest || git.readme() != publishReadme {
		t.Fatalf("rejected body %d changed readme", badRec.Code)
	}
	git.failPath = ""
	s := &server{opts: opts, limiter: map[string][]time.Time{}}
	s.retryFailedReadmes(context.Background())
	row, err = st.Projection(context.Background(), user.ID)
	if err != nil || row.SnapshotID != proj.snap.SnapshotID || row.ReadmeStatus != "applied" || row.ReadmeLastError != "" {
		t.Fatalf("after retry %+v %v", row, err)
	}
	pres, err := st.Presentation(context.Background(), user.ID)
	if err != nil || !pres.ReadmeMaterializedAt.Valid || pres.ReadmeSnapshotID != proj.snap.SnapshotID {
		t.Fatalf("applied %+v %v", pres.ReadmeSnapshotID, err)
	}
	if !strings.Contains(git.readme(), "raw.githubusercontent.com/rainhuang0220/rainhuang0220/main/wheretoken/preview-light.svg?v=") {
		t.Fatalf("retry did not apply the README\n%s", git.readme())
	}
	if publicSnapshotID(t, h, "rainhuang0220") != proj.snap.SnapshotID {
		t.Fatal("retry changed the projection")
	}
}

func TestCoalescedPutKeepsFailedReadmeForNewestSnapshot(t *testing.T) {
	git := newMemGit(publishReadme)
	st := readyStore(t)
	prevClock := st.now
	t.Cleanup(func() { st.now = prevClock })
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	st.now = func() time.Time { return now }
	opts := publishOptions(st, git)
	opts.Now = func() time.Time { return now }
	h := NewMux(opts)
	device, _, _ := seedOwner(t)
	base := int64(8_000)
	first := mustProjection(t, publicprofile.Input{
		Now: now, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", now.Add(-time.Hour), base)},
	})
	if got := putProjection(t, h, device, first.raw); got["readme"] != "materialized" || got["snapshot_id"] != first.snap.SnapshotID {
		t.Fatalf("first %+v", got)
	}
	user, err := st.UserByLogin(context.Background(), "rainhuang0220")
	if err != nil {
		t.Fatal(err)
	}
	if pres, err := st.Presentation(context.Background(), user.ID); err != nil || pres.ReadmeSnapshotID != first.snap.SnapshotID {
		t.Fatalf("applied first %+v %v", pres.ReadmeSnapshotID, err)
	}
	firstHex := strings.TrimPrefix(first.snap.SnapshotID, "sha256:")
	if !strings.Contains(git.readme(), firstHex) {
		t.Fatal("first README did not record the accepted snapshot")
	}

	now = now.Add(time.Hour + time.Minute)
	git.failPath = "wheretoken/preview-light.svg"
	failed := mustProjection(t, publicprofile.Input{
		Now: now, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", now.Add(-time.Hour), base+publicprofile.RefreshMinDelta)},
	})
	if publicprofile.TotalTokens(failed.snap)-publicprofile.TotalTokens(first.snap) < publicprofile.RefreshMinDelta {
		t.Fatalf("failed delta %d", publicprofile.TotalTokens(failed.snap)-publicprofile.TotalTokens(first.snap))
	}
	if got := putProjection(t, h, device, failed.raw); got["readme"] != "deferred" || got["snapshot_id"] != failed.snap.SnapshotID {
		t.Fatalf("failed sync %+v", got)
	}
	if publicSnapshotID(t, h, "rainhuang0220") != failed.snap.SnapshotID {
		t.Fatal("failed README rolled back the projection")
	}
	row, err := st.Projection(context.Background(), user.ID)
	if err != nil || row.ReadmeStatus != "failed" || row.DesiredSnapshotID != failed.snap.SnapshotID || row.ReadmeLastError != "github_write" {
		t.Fatalf("after failure %+v %v", row, err)
	}
	if pres, err := st.Presentation(context.Background(), user.ID); err != nil || pres.ReadmeSnapshotID != first.snap.SnapshotID || !pres.ReadmeMaterializedAt.Valid {
		t.Fatal("failure marked the newer README applied or dropped the previous one")
	}
	puts := git.puts
	readmeAfterFailure := git.readme()

	now = now.Add(time.Minute)
	newest := mustProjection(t, publicprofile.Input{
		Now: now, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", now.Add(-time.Hour), publicprofile.TotalTokens(failed.snap)+10_000)},
	})
	if newest.snap.AsOfDate != first.snap.AsOfDate || newest.snap.SnapshotID == failed.snap.SnapshotID {
		t.Fatalf("newest date %s id %s", newest.snap.AsOfDate, newest.snap.SnapshotID)
	}
	if publicprofile.TotalTokens(newest.snap) <= publicprofile.TotalTokens(failed.snap) {
		t.Fatal("newest snapshot did not move forward")
	}
	small := putProjection(t, h, device, newest.raw)
	if small["readme"] != "coalesced" || small["snapshot_id"] != newest.snap.SnapshotID || git.puts != puts || git.readme() != readmeAfterFailure {
		t.Fatalf("coalesced %+v puts %d -> %d", small, puts, git.puts)
	}
	row, err = st.Projection(context.Background(), user.ID)
	if err != nil || row.SnapshotID != newest.snap.SnapshotID || row.DesiredSnapshotID != newest.snap.SnapshotID || row.ReadmeStatus != "failed" || row.ReadmeLastError == "" {
		t.Fatalf("coalesced cleared the failure %+v %v", row, err)
	}
	if publicSnapshotID(t, h, "rainhuang0220") != newest.snap.SnapshotID {
		t.Fatal("coalesced PUT did not keep the newest projection")
	}
	ids, err := st.DuePublicationUserIDs(context.Background(), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, id := range ids {
		if id == user.ID {
			seen = true
		}
	}
	if !seen {
		t.Fatal("coalesced PUT dropped the user from the README retry set")
	}

	git.failPath = ""
	s := &server{opts: opts, limiter: map[string][]time.Time{}}
	s.retryFailedReadmes(context.Background())
	row, err = st.Projection(context.Background(), user.ID)
	if err != nil || row.SnapshotID != newest.snap.SnapshotID || row.ReadmeStatus != "applied" || row.ReadmeLastError != "" {
		t.Fatalf("after retry %+v %v", row, err)
	}
	pres, err := st.Presentation(context.Background(), user.ID)
	if err != nil || !pres.ReadmeMaterializedAt.Valid || pres.ReadmeSnapshotID != newest.snap.SnapshotID {
		t.Fatalf("retry applied %s err=%v", pres.ReadmeSnapshotID, err)
	}
	newestHex := strings.TrimPrefix(newest.snap.SnapshotID, "sha256:")
	if !strings.Contains(git.readme(), newestHex) || strings.Contains(git.readme(), firstHex) {
		t.Fatal("retry did not publish the newest snapshot")
	}
	if publicSnapshotID(t, h, "rainhuang0220") != newest.snap.SnapshotID {
		t.Fatal("retry changed the projection")
	}
}

// Integration test with MySQL: 20:00+08 usage is staged, not published.
// A midnight maintenance tick must not push a stale old-day snapshot; the
// first new-day client snapshot makes exactly one verified README update.
func TestHostedUsageMergesAtOwnerMidnightWithoutDoublePublish(t *testing.T) {
	git := newMemGit(publishReadme)
	st := readyStore(t)
	prevClock := st.now
	t.Cleanup(func() { st.now = prevClock })
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 9, 24, 19, 0, 0, 0, loc)
	st.now = func() time.Time { return now }
	opts := publishOptions(st, git)
	opts.Now = func() time.Time { return now }
	h := NewMux(opts)
	device, _, _ := seedOwner(t)
	const base int64 = 1_000_000
	first := mustProjection(t, publicprofile.Input{
		Now: now, Loc: loc, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", now.Add(-time.Hour), base)},
	})
	if got := putProjection(t, h, device, first.raw); got["readme"] != "materialized" {
		t.Fatalf("first %+v", got)
	}
	puts := git.puts
	now = time.Date(2026, 9, 24, 20, 0, 0, 0, loc)
	small := mustProjection(t, publicprofile.Input{
		Now: now, Loc: loc, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", now.Add(-time.Hour), base+4)},
	})
	if got := putProjection(t, h, device, small.raw); got["readme"] != "coalesced" || git.puts != puts {
		t.Fatalf("subthreshold readme=%v puts=%d", got["readme"], git.puts)
	}
	waiting := mustProjection(t, publicprofile.Input{
		Now: now, Loc: loc, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", now.Add(-time.Hour), base+publicprofile.RefreshMinDelta)},
	})
	if got := putProjection(t, h, device, waiting.raw); got["readme"] != "pending" || git.puts != puts {
		t.Fatalf("20:00 should defer %+v puts=%d", got, git.puts)
	}
	srv := &server{opts: opts, limiter: map[string][]time.Time{}}
	now = time.Date(2026, 9, 24, 23, 59, 0, 0, loc)
	srv.retryFailedReadmes(context.Background())
	if git.puts != puts {
		t.Fatal("published before midnight")
	}
	now = time.Date(2026, 9, 25, 0, 0, 0, 0, loc)
	srv.retryFailedReadmes(context.Background())
	if git.puts != puts {
		t.Fatal("published yesterday's buffered snapshot at midnight")
	}
	rolled := mustProjection(t, publicprofile.Input{
		Now: now, Loc: loc, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", now.Add(-time.Hour), base+publicprofile.RefreshMinDelta)},
	})
	if rolled.snap.AsOfDate == waiting.snap.AsOfDate {
		t.Fatal("rollover fixture dates identical")
	}
	if got := putProjection(t, h, device, rolled.raw); got["readme"] != "materialized" || git.puts <= puts {
		t.Fatalf("new-day update %+v puts=%d", got, git.puts)
	}
	after := git.puts
	srv.retryFailedReadmes(context.Background())
	if git.puts != after {
		t.Fatal("maintenance repeated the new-day publication")
	}
	user, err := st.UserByLogin(context.Background(), "rainhuang0220")
	if err != nil {
		t.Fatal(err)
	}
	pres, err := st.Presentation(context.Background(), user.ID)
	if err != nil || pres.ReadmeSnapshotID != rolled.snap.SnapshotID || !pres.VerifiedTotal.Valid || pres.VerifiedTotal.Int64 != publicprofile.TotalTokens(rolled.snap) {
		t.Fatalf("verified snapshot was not the rolled day: %s total=%+v err=%v", pres.ReadmeSnapshotID, pres.VerifiedTotal, err)
	}
}

func TestHostedReadmeIgnoresAnEarlierLocalDate(t *testing.T) {
	git := newMemGit(publishReadme)
	st := readyStore(t)
	h := publishMux(t, git)
	device, _, _ := seedOwner(t)
	day := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	first := mustProjection(t, publicprofile.Input{
		Now: day, Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", day.Add(-time.Hour), 4_000)},
	})
	if got := putProjection(t, h, device, first.raw); got["readme"] != "materialized" {
		t.Fatalf("first %+v", got)
	}
	puts := git.puts
	earlier := mustProjection(t, publicprofile.Input{
		Now: day.Add(-24 * time.Hour), Loc: time.UTC, Version: "test",
		Events: []event.UsageEvent{authEvent("claude", "anthropic", day.Add(-25*time.Hour), 4_000)},
	})
	if earlier.snap.AsOfDate >= first.snap.AsOfDate {
		t.Fatalf("fixture dates %s %s", earlier.snap.AsOfDate, first.snap.AsOfDate)
	}
	got := putProjection(t, h, device, earlier.raw)
	if got["readme"] != "coalesced" || git.puts != puts {
		t.Fatalf("earlier date readme=%v puts %d -> %d", got["readme"], puts, git.puts)
	}
	_ = st
}

func authEvent(source, vendor string, at time.Time, miss int64) event.UsageEvent {
	return event.UsageEvent{Source: source, Vendor: vendor, Timestamp: at, Miss: miss, Quality: event.QualityAuthoritative}
}

type builtProjection struct {
	raw  []byte
	snap publicprofile.Snapshot
}

func mustProjection(t *testing.T, in publicprofile.Input) builtProjection {
	t.Helper()
	snap, err := publicprofile.Build(in)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := publicprofile.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	return builtProjection{raw: raw, snap: snap}
}

func seedLogin(t *testing.T, id int64, login string) string {
	t.Helper()
	st := readyStore(t)
	user, err := st.UpsertGitHubUser(context.Background(), GitHubIdentity{ID: id, Login: login, AvatarURL: "https://avatars.githubusercontent.com/u/1"})
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := st.InsertDevice(context.Background(), user.ID, DeviceMeta{OS: "darwin", Arch: "arm64", ClientVersion: "test", Label: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func putProjection(t *testing.T, h http.Handler, token string, raw []byte) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/sync/public-profile", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync %d %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body
}

func publicSnapshotID(t *testing.T, h http.Handler, login string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/public-profile/"+login, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Snapshot struct {
			SnapshotID string `json:"snapshot_id"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Snapshot.SnapshotID
}

func agentByID(snap publicprofile.Snapshot, id string) (publicprofile.Breakdown, bool) {
	for _, row := range snap.Periods.All.ByAgent {
		if row.ID == id {
			return row, true
		}
	}
	return publicprofile.Breakdown{}, false
}

func (g *memGit) file(path string) []byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]byte(nil), g.files["rainhuang0220/rainhuang0220\n"+path].Body...)
}

func (g *memGit) replace(path string, body []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.files["rainhuang0220/rainhuang0220\n"+path] = memGitFile{SHA: memDigest(body), Body: append([]byte(nil), body...)}
}

func boolJSON(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func TestPublicProjectionSourceStatusRollout(t *testing.T) {
	git := newMemGit(publishReadme)
	h := publishMux(t, git)
	device, _, _ := seedOwner(t)
	day := time.Date(2026, 11, 16, 2, 32, 0, 0, time.UTC)
	ev := authEvent("kimi", "moonshot", day.Add(-time.Hour), 3_282_835)
	input := publicprofile.Input{Now: day, Loc: time.UTC, Version: "test", Events: []event.UsageEvent{ev}}
	legacy := mustProjection(t, input)
	if bytes.Contains(legacy.raw, []byte(`"source_status"`)) {
		t.Fatal("legacy fixture contains source evidence")
	}
	if got := putProjection(t, h, device, legacy.raw); got["snapshot_id"] != legacy.snap.SnapshotID {
		t.Fatalf("schema-aware hosted rejected legacy snapshot: %+v", got)
	}

	input.Now = day.Add(24 * time.Hour)
	input.SourceStatus = []publicprofile.SourceCoverage{{
		Source: "cursor", Status: publicprofile.SourceAuthRequired, CoverageThroughUTC: "2026-11-15",
		GapsUTC: []publicprofile.UTCGap{{From: "2026-11-16", To: "2026-11-17"}},
	}}
	candidate := mustProjection(t, input)
	if got := putProjection(t, h, device, candidate.raw); got["snapshot_id"] != candidate.snap.SnapshotID || got["readme"] != "materialized" {
		t.Fatalf("candidate was not accepted and published: %+v", got)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/public-profile/rainhuang0220", nil))
	view, err := publicprofile.ParseLiveEnvelope(rec.Body.Bytes())
	if err != nil || rec.Code != http.StatusOK || view.Snapshot.SnapshotID != candidate.snap.SnapshotID ||
		view.Wall.SnapshotID != candidate.snap.SnapshotID || view.Wall.AsOfDate != candidate.snap.AsOfDate ||
		len(view.Snapshot.SourceStatus) != 1 || view.Snapshot.SourceStatus[0].Status != publicprofile.SourceAuthRequired {
		t.Fatalf("candidate evidence lost on readback: status=%d err=%v", rec.Code, err)
	}
	if err := publicprofile.Validate(view.Snapshot); err != nil {
		t.Fatalf("hosted readback changed the revision: %v", err)
	}

	// An older reader may ignore the optional field. A hosted rollback
	// that strips the field must never reuse the resulting stale digest.
	trimmed := candidate.snap
	trimmed.SourceStatus = nil
	raw, err := json.Marshal(trimmed)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/sync/public-profile", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+device)
	blocked := httptest.NewRecorder()
	h.ServeHTTP(blocked, req)
	if blocked.Code != http.StatusBadRequest || publicSnapshotID(t, h, "rainhuang0220") != candidate.snap.SnapshotID {
		t.Fatalf("stripped evidence reused a verified digest: status=%d", blocked.Code)
	}
}
