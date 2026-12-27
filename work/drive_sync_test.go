package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDrive is a minimal Drive v3: one file in root, with OAuth refresh
// tokens, listing, media download, media update and multipart creation.
type fakeDrive struct {
	mu      sync.Mutex
	data    []byte
	mod     time.Time
	tokens  int
	uploads int
}

func (f *fakeDrive) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.FormValue("grant_type") != "refresh_token" || r.FormValue("client_id") != "cid" || r.FormValue("refresh_token") != "rt" {
			http.Error(w, `{"error":"invalid_grant","error_description":"bad refresh token"}`, http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.tokens++
		f.mu.Unlock()
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	authorized := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.data == nil {
			fmt.Fprint(w, `{"files":[]}`)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"files": []map[string]string{{"id": "file1", "name": bundleFile, "modifiedTime": f.mod.Format(time.RFC3339Nano)}}})
	})
	mux.HandleFunc("/drive/v3/files/file1", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.data == nil {
			http.NotFound(w, r)
			return
		}
		w.Write(f.data)
	})
	mux.HandleFunc("/upload/drive/v3/files/file1", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) || r.Method != http.MethodPatch {
			http.Error(w, "bad update", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.uploads++
		f.data = body
		f.mod = f.mod.Add(time.Second)
		json.NewEncoder(w).Encode(map[string]string{"id": "file1", "modifiedTime": f.mod.Format(time.RFC3339Nano)})
	})
	mux.HandleFunc("/upload/drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) || r.Method != http.MethodPost {
			http.Error(w, "bad create", http.StatusBadRequest)
			return
		}
		mt, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if !strings.HasPrefix(mt, "multipart/") {
			http.Error(w, "not multipart", http.StatusBadRequest)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		var data []byte
		for i := 0; ; i++ {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			body, _ := io.ReadAll(part)
			if i == 0 {
				var meta map[string]any
				if json.Unmarshal(body, &meta) != nil || meta["name"] != bundleFile {
					http.Error(w, "bad metadata", http.StatusBadRequest)
					return
				}
			} else {
				data = body
			}
		}
		if len(data) == 0 {
			http.Error(w, "no data", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.mod.IsZero() {
			f.mod = time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
		}
		f.uploads++
		f.data = data
		f.mod = f.mod.Add(time.Second)
		json.NewEncoder(w).Encode(map[string]string{"id": "file1", "modifiedTime": f.mod.Format(time.RFC3339Nano)})
	})
	return mux
}

func TestDriveClient(t *testing.T) {
	fake := &fakeDrive{}
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()
	oldAPI, oldTok := driveAPIBase, driveTokenBase
	driveAPIBase, driveTokenBase = srv.URL, srv.URL
	defer func() { driveAPIBase, driveTokenBase = oldAPI, oldTok }()

	c := newDriveClient(srv.Client(), driveSettings{ClientID: "cid", ClientSecret: "sec", RefreshToken: "rt"})
	ctx := t.Context()
	remote, err := c.get(ctx, bundleFile)
	if err != nil || len(remote.Data) != 0 {
		t.Fatalf("empty drive: %+v, %v", remote, err)
	}
	if mod, err := c.put(ctx, bundleFile, []byte(`{"a":1}`)); err != nil || mod.IsZero() {
		t.Fatalf("create: %v, %v", mod, err)
	}
	remote, err = c.get(ctx, bundleFile)
	if err != nil || !bytes.Equal(remote.Data, []byte(`{"a":1}`)) || remote.Modified.IsZero() {
		t.Fatalf("read created: %+v, %v", remote, err)
	}
	if _, err := c.put(ctx, bundleFile, []byte(`{"a":2}`)); err != nil {
		t.Fatalf("update: %v", err)
	}
	remote, _ = c.get(ctx, bundleFile)
	if string(remote.Data) != `{"a":2}` || fake.uploads != 2 {
		t.Fatalf("updated: %q, %d uploads", remote.Data, fake.uploads)
	}
	if fake.tokens != 1 {
		t.Fatalf("token asked %d times, want 1 cached", fake.tokens)
	}
}

// Two devices connecting to one Drive file share the setup: the second
// chooses whose setup to keep, then auto / manual modes decide when changes
// cross.
func TestDriveSync(t *testing.T) {
	before := syncDelay
	syncDelay = 0
	t.Cleanup(func() { syncDelay = before })
	oldAPI, oldTok := driveAPIBase, driveTokenBase
	fake := &fakeDrive{}
	srv := httptest.NewServer(fake.handler())
	defer func() {
		srv.Close()
		driveAPIBase, driveTokenBase = oldAPI, oldTok
	}()
	driveAPIBase, driveTokenBase = srv.URL, srv.URL

	a := setupApp(t)
	a.spawn = func(f func()) { f() }
	a.syncer.driveHTTP = srv.Client()
	a.set.Drive = driveSettings{ClientID: "cid", ClientSecret: "sec", RefreshToken: "rt"}
	a.connectDrive()
	if a.set.syncProvider() != "drive" || a.set.SyncAt.IsZero() || fake.data == nil {
		t.Fatalf("connect: provider %q, at %v, uploads %d, err %q, offer %+v", a.set.syncProvider(), a.set.SyncAt, fake.uploads, a.syncer.err, a.syncer.offer)
	}

	b := testApp()
	b.spawn = func(f func()) { f() }
	b.indDir, b.file = t.TempDir(), filepath.Join(t.TempDir(), "settings.json")
	b.syncer.driveHTTP = srv.Client()
	b.set.Drive = driveSettings{ClientID: "cid", ClientSecret: "sec", RefreshToken: "rt"}
	b.connectDrive()
	if b.set.syncProvider() == "drive" || b.syncer.offer == nil || !b.syncer.offer.drive {
		t.Fatalf("second device did not ask: provider %q, offer %+v, err %q", b.set.syncProvider(), b.syncer.offer, b.syncer.err)
	}
	b.settleOffer(true)
	if b.set.syncProvider() != "drive" || !slices.Equal(b.set.Watch, a.set.Watch) || loadSettings(b.file).SyncProvider != "drive" {
		t.Fatalf("took %v through %q, saved %q", b.set.Watch, b.set.syncProvider(), loadSettings(b.file).SyncProvider)
	}

	// Auto mode: a change on a is uploaded and b takes it.
	a.set.Watch = append(a.set.Watch, "SOLUSDT")
	a.save()
	if !slices.Contains(b.set.Watch, "SOLUSDT") {
		b.pullSync()
	}
	if !slices.Contains(b.set.Watch, "SOLUSDT") {
		t.Fatalf("b did not take a's auto change: %v", b.set.Watch)
	}

	// Manual mode: b's local change waits for 立即同步.
	b.setSyncMode("manual")
	b.set.Watch = append(b.set.Watch, "XRPUSDT")
	b.save()
	if bytes.Contains(fake.data, []byte("XRPUSDT")) {
		t.Fatal("manual mode uploaded a change by itself")
	}
	b.syncNow()
	if !bytes.Contains(fake.data, []byte("XRPUSDT")) {
		t.Fatalf("manual sync did not upload b's change: err %q uploads %d watch %v", b.syncer.err, fake.uploads, b.set.Watch)
	}

	// A newer remote change is taken when b syncs by hand, not before.
	a.set.Watch = append(a.set.Watch, "ADAUSDT")
	a.save()
	if slices.Contains(b.set.Watch, "ADAUSDT") {
		t.Fatal("manual mode took a change by itself")
	}
	b.syncNow()
	if !slices.Contains(b.set.Watch, "ADAUSDT") {
		t.Fatalf("manual sync did not take a's change: %v", b.set.Watch)
	}

	// A third device configured for Drive pulls once at startup, even in manual mode.
	c := testApp()
	c.spawn = func(f func()) { f() }
	c.indDir, c.file = t.TempDir(), filepath.Join(t.TempDir(), "settings.json")
	c.syncer.driveHTTP = srv.Client()
	c.set.Drive = driveSettings{ClientID: "cid", RefreshToken: "rt"}
	c.set.SyncProvider, c.set.SyncMode = "drive", "manual"
	c.watchSync()
	if !slices.Contains(c.set.Watch, "ADAUSDT") {
		t.Fatalf("startup pull missed: %v", c.set.Watch)
	}
	c.stopSync()

	// Changing credentials to a bad token reports Drive's error, not a crash.
	d := testApp()
	d.spawn = func(f func()) { f() }
	d.syncer.driveHTTP = srv.Client()
	d.set.Drive = driveSettings{ClientID: "cid", RefreshToken: "bad"}
	d.connectDrive()
	if d.syncer.err == "" || !strings.Contains(d.syncer.err, "bad refresh token") {
		t.Fatalf("bad credentials said %q", d.syncer.err)
	}
}

func TestDriveSyncPage(t *testing.T) {
	oldAPI, oldTok := driveAPIBase, driveTokenBase
	fake := &fakeDrive{}
	srv := httptest.NewServer(fake.handler())
	defer func() {
		srv.Close()
		driveAPIBase, driveTokenBase = oldAPI, oldTok
	}()
	driveAPIBase, driveTokenBase = srv.URL, srv.URL

	a := setupApp(t)
	a.spawn = func(f func()) { f() }
	a.syncer.driveHTTP = srv.Client()
	if _, err := os.Stat(filepath.Join(t.TempDir(), "x")); err != nil {
		_ = err
	}
	tt := syncPageOf(t, a)
	for _, want := range []string{"Google 云端硬盘", "自动同步", "手动同步", "连接 Google 云端硬盘"} {
		if !tt.HasText(want) {
			t.Fatalf("sync page no %q", want)
		}
	}
	a.set.Drive = driveSettings{ClientID: "cid", RefreshToken: "rt"}
	a.publishUI()
	tt.Frame()
	click(t, tt, "连接 Google 云端硬盘")
	if a.set.syncProvider() != "drive" || !tt.HasText("已连接") || !tt.HasText("立即同步") {
		t.Fatalf("connected: provider %q, texts %v", a.set.syncProvider(), tt.Texts())
	}
	// The mode buttons are labels the tester finds; pressing manual switches.
	click(t, tt, "手动同步")
	if a.set.syncMode() != "manual" {
		t.Fatalf("mode %q", a.set.syncMode())
	}
	click(t, tt, "停止同步")
	if a.set.syncProvider() == "drive" || a.set.Drive != (driveSettings{}) {
		t.Fatalf("stop: %+v, drive %+v", a.set.SyncProvider, a.set.Drive)
	}
}
