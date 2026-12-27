package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Google Drive's REST endpoints, overridable in tests.
var (
	driveAPIBase   = "https://www.googleapis.com"
	driveTokenBase = "https://oauth2.googleapis.com"
)

const driveMaxBody = 32 << 20

// driveClient reads and writes one file in the user's My Drive using an
// OAuth refresh token. It is safe for concurrent use.
type driveClient struct {
	HTTP         *http.Client
	ClientID     string
	ClientSecret string
	RefreshToken string

	mu    sync.Mutex
	token string
	exp   time.Time
}

func newDriveClient(h *http.Client, d driveSettings) *driveClient {
	if h == nil {
		h = &http.Client{Timeout: 30 * time.Second}
	}
	return &driveClient{
		HTTP:         h,
		ClientID:     strings.TrimSpace(d.ClientID),
		ClientSecret: strings.TrimSpace(d.ClientSecret),
		RefreshToken: strings.TrimSpace(d.RefreshToken),
	}
}

func (c *driveClient) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.token != "" && time.Now().Before(c.exp.Add(-time.Minute)) {
		tok := c.token
		c.mu.Unlock()
		return tok, nil
	}
	c.mu.Unlock()

	form := url.Values{
		"client_id":     {c.ClientID},
		"refresh_token": {c.RefreshToken},
		"grant_type":    {"refresh_token"},
	}
	if c.ClientSecret != "" {
		form.Set("client_secret", c.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, driveTokenBase+"/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("OAuth token (%d): %s", res.StatusCode, driveSnippet(raw))
	}
	if res.StatusCode >= 400 || out.AccessToken == "" {
		why := out.Description
		if why == "" {
			why = out.Error
		}
		if why == "" {
			why = driveSnippet(raw)
		}
		return "", errors.New(why)
	}
	c.mu.Lock()
	c.token, c.exp = out.AccessToken, time.Now().Add(time.Duration(out.ExpiresIn)*time.Second)
	c.mu.Unlock()
	return out.AccessToken, nil
}

func (c *driveClient) invalidate() {
	c.mu.Lock()
	c.token, c.exp = "", time.Time{}
	c.mu.Unlock()
}

func driveSnippet(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// call sends an authorized request, retrying once when the access token has
// expired, and returns the response body.
func (c *driveClient) call(ctx context.Context, method, target, contentType string, body []byte) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := c.accessToken(ctx)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		res, err := c.HTTP.Do(req)
		if err != nil {
			return nil, err
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, driveMaxBody))
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		if res.StatusCode == http.StatusUnauthorized && attempt == 0 {
			c.invalidate()
			continue
		}
		if res.StatusCode >= 400 {
			return nil, fmt.Errorf("Google Drive (%d): %s", res.StatusCode, driveSnippet(raw))
		}
		return raw, nil
	}
	return nil, errors.New("Google Drive: unauthorized")
}

type driveRemote struct {
	ID       string
	Modified time.Time
	Data     []byte
}

// find lists the file by name in My Drive's root and returns its id and
// modification time, or "" if there is none.
func (c *driveClient) find(ctx context.Context, name string) (string, time.Time, error) {
	q := fmt.Sprintf("name='%s' and trashed=false and 'root' in parents", strings.ReplaceAll(name, "'", "\\'"))
	v := url.Values{
		"q":      {q},
		"spaces": {"drive"},
		"fields": {"files(id,name,modifiedTime)"},
	}
	raw, err := c.call(ctx, http.MethodGet, driveAPIBase+"/drive/v3/files?"+v.Encode(), "", nil)
	if err != nil {
		return "", time.Time{}, err
	}
	var out struct {
		Files []struct {
			ID       string `json:"id"`
			Modified string `json:"modifiedTime"`
		} `json:"files"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", time.Time{}, fmt.Errorf("Google Drive list: %w", err)
	}
	if len(out.Files) == 0 {
		return "", time.Time{}, nil
	}
	f := out.Files[0]
	mod, _ := time.Parse(time.RFC3339Nano, f.Modified)
	return f.ID, mod, nil
}

// get reads the file by name; nil Data means the file does not exist yet.
func (c *driveClient) get(ctx context.Context, name string) (driveRemote, error) {
	id, mod, err := c.find(ctx, name)
	if err != nil || id == "" {
		return driveRemote{}, err
	}
	raw, err := c.call(ctx, http.MethodGet, driveAPIBase+"/drive/v3/files/"+url.PathEscape(id)+"?alt=media", "", nil)
	if err != nil {
		return driveRemote{}, err
	}
	return driveRemote{ID: id, Modified: mod, Data: raw}, nil
}

// put creates or updates the file by name and returns its new modification
// time.
func (c *driveClient) put(ctx context.Context, name string, data []byte) (time.Time, error) {
	id, _, err := c.find(ctx, name)
	if err != nil {
		return time.Time{}, err
	}
	if id != "" {
		raw, err := c.call(ctx, http.MethodPatch, driveAPIBase+"/upload/drive/v3/files/"+url.PathEscape(id)+"?uploadType=media&fields=id,modifiedTime", "application/json", data)
		if err != nil {
			return time.Time{}, err
		}
		return driveModified(raw), nil
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	meta, _ := json.Marshal(map[string]any{"name": name, "parents": []string{"root"}, "mimeType": "application/json"})
	h := make(textproto.MIMEHeader)
	h.Set("Content-Type", "application/json; charset=UTF-8")
	part, err := mw.CreatePart(h)
	if err != nil {
		return time.Time{}, err
	}
	if _, err := part.Write(meta); err != nil {
		return time.Time{}, err
	}
	h = make(textproto.MIMEHeader)
	h.Set("Content-Type", "application/json")
	part, err = mw.CreatePart(h)
	if err != nil {
		return time.Time{}, err
	}
	if _, err := part.Write(data); err != nil {
		return time.Time{}, err
	}
	if err := mw.Close(); err != nil {
		return time.Time{}, err
	}
	raw, err := c.call(ctx, http.MethodPost, driveAPIBase+"/upload/drive/v3/files?uploadType=multipart&fields=id,modifiedTime", mw.FormDataContentType(), buf.Bytes())
	if err != nil {
		return time.Time{}, err
	}
	return driveModified(raw), nil
}

func driveModified(raw []byte) time.Time {
	var out struct {
		Modified string `json:"modifiedTime"`
	}
	if json.Unmarshal(raw, &out) == nil {
		if t, err := time.Parse(time.RFC3339Nano, out.Modified); err == nil {
			return t
		}
	}
	return time.Now().UTC()
}
