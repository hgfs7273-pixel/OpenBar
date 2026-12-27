package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"candle/lang"
)

const driveTimeout = 30 * time.Second

// driveConfigured is whether this machine has what Drive needs: an OAuth
// client id and a refresh token.
func (a *application) driveConfigured() bool {
	d := a.set.Drive
	return strings.TrimSpace(d.ClientID) != "" && strings.TrimSpace(d.RefreshToken) != ""
}

// syncActive is whether a sync source is configured: a folder, or Drive.
func (a *application) syncActive() bool {
	if a.set.syncProvider() == "drive" {
		return a.driveConfigured()
	}
	return a.set.SyncDir != ""
}

// driveClient keeps one client per credential set so its access token lasts.
func (a *application) driveClient() *driveClient {
	h := a.syncer.driveHTTP
	if h == nil {
		h = a.bin.HTTP
	}
	creds := a.set.Drive
	if c := a.syncer.drive; c != nil && a.syncer.driveFor == creds && c.HTTP == h {
		return c
	}
	c := newDriveClient(h, creds)
	a.syncer.drive, a.syncer.driveFor = c, creds
	return c
}

// connectDrive checks the credentials against Drive: a file there waits for
// the user to say whose setup to keep; none and this machine's is uploaded.
func (a *application) connectDrive() {
	a.syncer.err, a.syncer.offer = "", nil
	if !a.driveConfigured() {
		a.syncer.err = lang.T("请先填写 Google OAuth 客户端 ID 和刷新令牌")
		a.publishUI()
		return
	}
	if a.syncer.driveBusy {
		return
	}
	a.syncer.driveBusy = true
	cl := a.driveClient()
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), driveTimeout)
		defer cancel()
		remote, err := cl.get(ctx, bundleFile)
		var b configBundle
		var s settings
		var perr error
		if err == nil && len(remote.Data) > 0 {
			b, s, perr = parseBundle(remote.Data)
		}
		a.post(func() {
			a.syncer.driveBusy = false
			defer a.publishUI()
			switch {
			case err != nil:
				a.syncer.err = lang.F("Google 云端硬盘连接失败：%s", err)
			case perr != nil:
				a.syncer.err = lang.F("云端硬盘里的 %s 读不出来：%s", bundleFile, perr)
			case len(remote.Data) > 0:
				a.syncer.offer = &syncOffer{drive: true, b: b, s: s, mod: remote.Modified}
			default:
				a.set.SyncProvider, a.set.SyncAt, a.syncer.sum = "drive", time.Time{}, [32]byte{}
				a.syncer.driveMod = time.Time{}
				a.syncer.err = ""
				a.updateSyncWatch()
				a.pushSync()
			}
		})
	})
}

// settleDriveOffer finishes connecting Drive after the user picked whose
// setup to keep.
func (a *application) settleDriveOffer(o *syncOffer, theirs bool) {
	if !theirs {
		a.set.SyncProvider, a.set.SyncAt, a.syncer.sum = "drive", time.Time{}, [32]byte{}
		a.syncer.driveMod, a.syncer.err = time.Time{}, ""
		a.updateSyncWatch()
		a.pushSync()
		a.publishUI()
		return
	}
	a.set.SyncProvider = "drive"
	a.syncer.applying = true
	err := a.replaceSetup(o.b, o.s)
	a.syncer.applying = false
	if err != nil {
		a.syncer.err = err.Error()
		a.publishUI()
		return
	}
	a.syncer.driveMod = o.mod
	a.syncedDrive(o.b.Saved)
	a.publishUI()
}

// syncedDrive keeps that the setup here is the Drive file's, saved at.
func (a *application) syncedDrive(at time.Time) {
	a.set.SyncProvider, a.set.SyncAt, a.syncer.err = "drive", at, ""
	a.updateSyncWatch()
	a.syncer.applying = true
	a.save()
	a.syncer.applying = false
	_, a.syncer.sum, _ = a.bundle(at)
}

// pushDrive uploads the setup to Drive unless the file already has it.
func (a *application) pushDrive() {
	if !a.driveConfigured() {
		return
	}
	if a.syncer.driveBusy {
		a.syncer.driveAgain = true
		return
	}
	now := time.Now().UTC()
	data, sum, err := a.bundle(now)
	if err != nil {
		a.syncer.err = lang.F("同步配置生成失败：%s", err)
		return
	}
	if sum == a.syncer.sum {
		return
	}
	a.syncer.driveBusy = true
	cl := a.driveClient()
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), driveTimeout)
		defer cancel()
		mod, err := cl.put(ctx, bundleFile, data)
		a.post(func() {
			a.syncer.driveBusy = false
			defer a.publishUI()
			if a.set.syncProvider() != "drive" {
				return
			}
			if err != nil {
				a.syncer.err = lang.F("Google 云端硬盘写入失败：%s", err)
				return
			}
			a.syncer.err, a.syncer.sum, a.syncer.driveMod = "", sum, mod
			a.set.SyncAt = now
			saveSettings(a.file, a.current())
			if a.syncer.driveAgain {
				a.syncer.driveAgain = false
				a.pushDrive()
			}
		})
	})
}

// pullDrive reads the Drive file; when force (立即同步) or auto mode, the
// newer side wins and this machine's changes are pushed when the file has
// none newer.
func (a *application) pullDrive(force bool) {
	if !a.driveConfigured() {
		if force {
			a.syncer.err = lang.T("请先填写 Google OAuth 客户端 ID 和刷新令牌")
			a.publishUI()
		}
		return
	}
	if a.syncer.driveBusy {
		if force {
			a.syncer.driveAgain = false
		}
		return
	}
	a.syncer.driveBusy = true
	cl := a.driveClient()
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), driveTimeout)
		defer cancel()
		remote, err := cl.get(ctx, bundleFile)
		a.post(func() {
			a.syncer.driveBusy = false
			defer a.publishUI()
			if a.set.syncProvider() != "drive" {
				return
			}
			switch {
			case err != nil:
				a.syncer.err = lang.F("Google 云端硬盘读取失败：%s", err)
			case len(remote.Data) == 0:
				a.syncer.err, a.syncer.sum, a.syncer.driveMod = "", [32]byte{}, time.Time{}
				if a.set.syncMode() == "auto" || force {
					a.pushSync()
				}
			default:
				b, s, perr := parseBundle(remote.Data)
				if perr != nil {
					a.syncer.err = lang.F("云端硬盘里的 %s 读不出来：%s", bundleFile, perr)
					a.syncer.driveMod = remote.Modified
					return
				}
				if b.Saved.Equal(a.set.SyncAt) {
					a.syncer.err, a.syncer.driveMod = "", remote.Modified
					if a.set.syncMode() == "auto" || force {
						a.pushSync()
					}
					return
				}
				if a.modalOpen() || a.drag != dragNone || a.creating != nil {
					if force {
						a.syncer.err = lang.T("请先关闭当前对话框再同步")
					}
					return
				}
				a.syncer.applying = true
				err = a.takeBundle(b, s)
				a.syncer.applying = false
				if err != nil {
					a.syncer.err = err.Error()
					return
				}
				a.syncer.driveMod = remote.Modified
				a.syncedDrive(b.Saved)
			}
		})
	})
}

// syncNow checks both sides now: the newer setup is kept; when Drive or the
// folder has nothing newer, this machine's changes are written.
func (a *application) syncNow() {
	a.syncer.err = ""
	if a.set.syncProvider() == "drive" {
		a.pullDrive(true)
		a.publishUI()
		return
	}
	a.syncFolderNow()
	a.publishUI()
}

// syncFolderNow is 立即同步 for a sync folder.
func (a *application) syncFolderNow() {
	dir := a.set.SyncDir
	if dir == "" {
		return
	}
	path := filepath.Join(dir, bundleFile)
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		a.syncer.sum = [32]byte{}
		a.pushSync()
		return
	}
	if err != nil {
		a.syncer.err = lang.F("同步文件夹读不出来：%s", err)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		a.syncer.err = lang.F("同步文件夹读不出来：%s", err)
		return
	}
	b, s, err := parseBundle(data)
	if err != nil {
		a.syncer.err = lang.F("文件夹里的 %s 读不出来：%s", bundleFile, err)
		return
	}
	if b.Saved.Equal(a.set.SyncAt) {
		a.syncer.mod = info.ModTime()
		a.pushSync()
		return
	}
	if a.modalOpen() || a.drag != dragNone || a.creating != nil {
		a.syncer.err = lang.T("请先关闭当前对话框再同步")
		return
	}
	if err := a.takeBundle(b, s); err != nil {
		a.syncer.err = err.Error()
		return
	}
	a.syncer.mod = info.ModTime()
	a.synced(dir, b.Saved)
}

// setSyncMode switches auto (changes staged and polled) and manual (only
// 立即同步 writes or reads the remote).
func (a *application) setSyncMode(mode string) {
	if mode != "manual" {
		mode = "auto"
	}
	if a.set.syncMode() == mode {
		return
	}
	a.set.SyncMode = mode
	a.updateSyncWatch()
	a.save()
	a.publishUI()
}
