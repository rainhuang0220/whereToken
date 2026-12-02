package hosted

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrGitConflict     = errors.New("remote content changed")
	ErrGitMissing      = errors.New("remote file missing")
	ErrGitUnconfigured = errors.New("github app unconfigured")
	ErrGitAuth         = errors.New("github auth")
	ErrGitTransient    = errors.New("github transient")
)

// GitRateLimitError is a GitHub primary or secondary rate limit.
// Wait is taken from Retry-After or X-RateLimit-Reset and is capped.
type GitRateLimitError struct {
	Wait time.Duration
}

func (e *GitRateLimitError) Error() string { return "github rate limit" }

// ContentFile is one allowlisted repository file.
type ContentFile struct {
	SHA     string
	Content []byte
}

// CommitIdentity is a git author or committer. Email is a GitHub noreply
// address the caller already derived from an authenticated account.
type CommitIdentity struct {
	Name  string
	Email string
}

// CommitFile is one path in a single git commit. ExpectedSHA is the blob
// SHA the caller read. An empty SHA creates the path. A mismatch is a
// conflict and writes nothing.
type CommitFile struct {
	Path        string
	Content     []byte
	ExpectedSHA string
}

// ContentsClient reads and writes exact paths. CommitFiles writes every
// path in one commit. Callers supply the repo, path, and expected SHA.
// The browser never does.
type ContentsClient interface {
	GetFile(ctx context.Context, repo, path, ref string) (ContentFile, error)
	PutFile(ctx context.Context, repo, path, branch, message string, content []byte, expectedSHA string) (string, error)
	CommitFiles(ctx context.Context, repo, branch, message string, files []CommitFile, author *CommitIdentity) (string, error)
}

type appContents struct {
	appID          string
	installationID string
	key            *rsa.PrivateKey
	api            string
	client         *http.Client
	now            func() time.Time

	mu       sync.Mutex
	token    string
	expiry   time.Time
	botName  string
	botEmail string
}

func parseAppKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("github app key")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("github app key")
	}
	return key, nil
}

func newAppContents(cfg ProfilePublish, now func() time.Time) (*appContents, error) {
	if strings.TrimSpace(cfg.AppID) == "" || strings.TrimSpace(cfg.InstallationID) == "" || len(cfg.PrivateKeyPEM) == 0 || strings.TrimSpace(cfg.Repo) == "" {
		return nil, ErrGitUnconfigured
	}
	key, err := parseAppKey(cfg.PrivateKeyPEM)
	if err != nil {
		return nil, err
	}
	if now == nil {
		now = time.Now
	}
	return &appContents{
		appID:          cfg.AppID,
		installationID: cfg.InstallationID,
		key:            key,
		api:            "https://api.github.com",
		client:         &http.Client{Timeout: 15 * time.Second},
		now:            now,
	}, nil
}

func signAppJWT(appID string, key *rsa.PrivateKey, now time.Time) (string, error) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims := fmt.Sprintf(`{"iat":%d,"exp":%d,"iss":%q}`, now.Add(-60*time.Second).Unix(), now.Add(8*time.Minute).Unix(), appID)
	payload := base64.RawURLEncoding.EncodeToString([]byte(claims))
	signing := header + "." + payload
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (c *appContents) installationToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.now().Add(time.Minute).Before(c.expiry) {
		return c.token, nil
	}
	jwt, err := signAppJWT(c.appID, c.key, c.now())
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.api+"/app/installations/"+c.installationID+"/access_tokens", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "whereToken-hosted")
	res, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	if err != nil {
		return "", err
	}
	if res.StatusCode >= 300 {
		return "", fmt.Errorf("github installation token: http %d", res.StatusCode)
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Token == "" {
		return "", errors.New("github installation token")
	}
	c.token = out.Token
	c.expiry = out.ExpiresAt
	return c.token, nil
}

func (c *appContents) GetFile(ctx context.Context, repo, path, ref string) (ContentFile, error) {
	tok, err := c.installationToken(ctx)
	if err != nil {
		return ContentFile{}, err
	}
	u := c.api + "/repos/" + repo + "/contents/" + path
	if ref != "" {
		u += "?ref=" + ref
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return ContentFile{}, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "whereToken-hosted")
	res, err := c.client.Do(req)
	if err != nil {
		return ContentFile{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return ContentFile{}, err
	}
	if res.StatusCode == http.StatusNotFound {
		return ContentFile{}, ErrGitMissing
	}
	if res.StatusCode >= 300 {
		return ContentFile{}, classifyGitStatus(res.StatusCode, res.Header, body, c.now())
	}
	var out struct {
		SHA      string `json:"sha"`
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.SHA == "" {
		return ContentFile{}, errors.New("github get")
	}
	if out.Encoding != "base64" && out.Encoding != "" {
		return ContentFile{}, errors.New("github encoding")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
	if err != nil {
		return ContentFile{}, err
	}
	return ContentFile{SHA: out.SHA, Content: raw}, nil
}

func (c *appContents) PutFile(ctx context.Context, repo, path, branch, message string, content []byte, expectedSHA string) (string, error) {
	tok, err := c.installationToken(ctx)
	if err != nil {
		return "", err
	}
	payload := map[string]string{
		"message": message,
		"content": base64.StdEncoding.EncodeToString(content),
		"branch":  branch,
	}
	if expectedSHA != "" {
		payload["sha"] = expectedSHA
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.api+"/repos/"+repo+"/contents/"+path, strings.NewReader(string(raw)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "whereToken-hosted")
	res, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if res.StatusCode == http.StatusConflict || (res.StatusCode == http.StatusUnprocessableEntity && strings.Contains(strings.ToLower(string(body)), "sha")) {
		return "", ErrGitConflict
	}
	if res.StatusCode >= 300 {
		return "", classifyGitStatus(res.StatusCode, res.Header, body, c.now())
	}
	var out struct {
		Content struct {
			SHA string `json:"sha"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Content.SHA == "" {
		return "", errors.New("github put")
	}
	return out.Content.SHA, nil
}

func classifyGitStatus(code int, header http.Header, body []byte, now time.Time) error {
	if now.IsZero() {
		now = time.Now()
	}
	text := strings.ToLower(string(body))
	switch code {
	case http.StatusUnauthorized:
		return ErrGitAuth
	case http.StatusForbidden:
		if gitRateLimited(header, text) {
			return &GitRateLimitError{Wait: gitRetryWait(header, now)}
		}
		return ErrGitAuth
	case http.StatusTooManyRequests:
		return &GitRateLimitError{Wait: gitRetryWait(header, now)}
	default:
		if code >= 500 {
			return ErrGitTransient
		}
		return fmt.Errorf("github http %d", code)
	}
}

func gitRateLimited(header http.Header, body string) bool {
	if header.Get("Retry-After") != "" || header.Get("X-RateLimit-Remaining") == "0" {
		return true
	}
	return strings.Contains(body, "rate limit") || strings.Contains(body, "secondary rate")
}

func gitRetryWait(header http.Header, now time.Time) time.Duration {
	const capWait = 6 * time.Hour
	wait := 30 * time.Second
	if v := strings.TrimSpace(header.Get("Retry-After")); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
			wait = time.Duration(secs) * time.Second
		} else if when, err := http.ParseTime(v); err == nil {
			wait = when.Sub(now)
		}
	} else if v := strings.TrimSpace(header.Get("X-RateLimit-Reset")); v != "" {
		if sec, err := strconv.ParseInt(v, 10, 64); err == nil {
			wait = time.Unix(sec, 0).Sub(now)
		}
	}
	if wait < 0 {
		wait = 0
	}
	if wait > capWait {
		wait = capWait
	}
	return wait
}

// CommitFiles creates one commit for every path. The branch moves only when
// the update is a fast-forward from the commit that was read. When author is
// set, the committer stays the GitHub App so GitHub can still sign the commit.
func (c *appContents) CommitFiles(ctx context.Context, repo, branch, message string, files []CommitFile, author *CommitIdentity) (string, error) {
	if strings.TrimSpace(message) == "" || len(files) == 0 {
		return "", errors.New("github commit")
	}
	tok, err := c.installationToken(ctx)
	if err != nil {
		return "", err
	}
	head, err := c.gitSHA(ctx, tok, "GET", "/repos/"+repo+"/git/ref/heads/"+branch, nil, "object", "sha")
	if err != nil {
		return "", err
	}
	unchanged := true
	for _, file := range files {
		current, err := c.GetFile(ctx, repo, file.Path, branch)
		if err != nil && !errors.Is(err, ErrGitMissing) {
			return "", err
		}
		if file.ExpectedSHA == "" {
			if err == nil {
				return "", ErrGitConflict
			}
			unchanged = false
			continue
		}
		if err != nil || current.SHA != file.ExpectedSHA {
			return "", ErrGitConflict
		}
		if !bytes.Equal(current.Content, file.Content) {
			unchanged = false
		}
	}
	again, err := c.gitSHA(ctx, tok, "GET", "/repos/"+repo+"/git/ref/heads/"+branch, nil, "object", "sha")
	if err != nil {
		return "", err
	}
	if again != head {
		return "", ErrGitConflict
	}
	if unchanged {
		return head, nil
	}
	var committer *CommitIdentity
	if author != nil {
		bot, err := c.botIdentity(ctx)
		if err != nil {
			return "", err
		}
		committer = &bot
	}
	tree, err := c.gitSHA(ctx, tok, "GET", "/repos/"+repo+"/git/commits/"+head, nil, "tree", "sha")
	if err != nil {
		return "", err
	}
	entries := make([]map[string]string, 0, len(files))
	for _, file := range files {
		blob, err := c.gitSHA(ctx, tok, "POST", "/repos/"+repo+"/git/blobs", map[string]string{
			"content":  base64.StdEncoding.EncodeToString(file.Content),
			"encoding": "base64",
		}, "", "sha")
		if err != nil {
			return "", err
		}
		entries = append(entries, map[string]string{"path": file.Path, "mode": "100644", "type": "blob", "sha": blob})
	}
	nextTree, err := c.gitPost(ctx, tok, "/repos/"+repo+"/git/trees", map[string]any{"base_tree": tree, "tree": entries})
	if err != nil {
		return "", err
	}
	treeSHA, _ := nextTree["sha"].(string)
	if treeSHA == "" {
		return "", errors.New("github tree")
	}
	body := map[string]any{"message": message, "tree": treeSHA, "parents": []string{head}}
	if author != nil {
		body["author"] = map[string]string{"name": author.Name, "email": author.Email}
		body["committer"] = map[string]string{"name": committer.Name, "email": committer.Email}
	}
	commit, err := c.gitPost(ctx, tok, "/repos/"+repo+"/git/commits", body)
	if err != nil {
		return "", err
	}
	commitSHA, _ := commit["sha"].(string)
	if commitSHA == "" {
		return "", errors.New("github commit")
	}
	if _, err := c.gitPostMethod(ctx, tok, http.MethodPatch, "/repos/"+repo+"/git/refs/heads/"+branch, map[string]any{"sha": commitSHA, "force": false}); err != nil {
		return "", err
	}
	return commitSHA, nil
}

func (c *appContents) botIdentity(ctx context.Context) (CommitIdentity, error) {
	c.mu.Lock()
	if c.botEmail != "" {
		id := CommitIdentity{Name: c.botName, Email: c.botEmail}
		c.mu.Unlock()
		return id, nil
	}
	c.mu.Unlock()
	jwt, err := signAppJWT(c.appID, c.key, c.now())
	if err != nil {
		return CommitIdentity{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+"/app", nil)
	if err != nil {
		return CommitIdentity{}, err
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "whereToken-hosted")
	res, err := c.client.Do(req)
	if err != nil {
		return CommitIdentity{}, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	if err != nil {
		return CommitIdentity{}, err
	}
	if res.StatusCode >= 300 {
		return CommitIdentity{}, fmt.Errorf("github app: http %d", res.StatusCode)
	}
	var app struct {
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal(raw, &app); err != nil || app.Slug == "" {
		return CommitIdentity{}, errors.New("github app")
	}
	login := app.Slug + "[bot]"
	userReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+"/users/"+login, nil)
	if err != nil {
		return CommitIdentity{}, err
	}
	userReq.Header.Set("Accept", "application/vnd.github+json")
	userReq.Header.Set("User-Agent", "whereToken-hosted")
	userRes, err := c.client.Do(userReq)
	if err != nil {
		return CommitIdentity{}, err
	}
	defer userRes.Body.Close()
	userRaw, err := io.ReadAll(io.LimitReader(userRes.Body, 1<<16))
	if err != nil {
		return CommitIdentity{}, err
	}
	if userRes.StatusCode >= 300 {
		return CommitIdentity{}, fmt.Errorf("github bot: http %d", userRes.StatusCode)
	}
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	if err := json.Unmarshal(userRaw, &user); err != nil || user.ID <= 0 || user.Login != login {
		return CommitIdentity{}, errors.New("github bot")
	}
	id := CommitIdentity{Name: user.Login, Email: fmt.Sprintf("%d+%s@users.noreply.github.com", user.ID, user.Login)}
	c.mu.Lock()
	c.botName = id.Name
	c.botEmail = id.Email
	c.mu.Unlock()
	return id, nil
}

func (c *appContents) gitSHA(ctx context.Context, token, method, path string, payload map[string]string, parent, field string) (string, error) {
	var body any
	if payload != nil {
		body = payload
	}
	obj, err := c.gitPostMethod(ctx, token, method, path, body)
	if err != nil {
		return "", err
	}
	if parent != "" {
		child, _ := obj[parent].(map[string]any)
		value, _ := child[field].(string)
		if value == "" {
			return "", errors.New("github " + parent)
		}
		return value, nil
	}
	value, _ := obj[field].(string)
	if value == "" {
		return "", errors.New("github " + field)
	}
	return value, nil
}

func (c *appContents) gitPost(ctx context.Context, token, path string, payload any) (map[string]any, error) {
	return c.gitPostMethod(ctx, token, http.MethodPost, path, payload)
}

func (c *appContents) gitPostMethod(ctx context.Context, token, method, path string, payload any) (map[string]any, error) {
	var reader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		reader = strings.NewReader(string(raw))
	}
	if method == "PATCH" {
		method = http.MethodPatch
	}
	req, err := http.NewRequestWithContext(ctx, method, c.api+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "whereToken-hosted")
	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusConflict || res.StatusCode == http.StatusUnprocessableEntity {
		return nil, ErrGitConflict
	}
	if res.StatusCode >= 300 {
		return nil, classifyGitStatus(res.StatusCode, res.Header, raw, c.now())
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, errors.New("github json")
	}
	return obj, nil
}
