package app

// tc_bg: a custom theme's full-size background image (T3Code #36680). The
// theme editor's Style picks a JPEG, PNG or WebP of up to 16 MB, copied
// into Alma's data folder so moving or deleting the original keeps the
// theme whole; the conversation pane wears it, covered and centred, under
// a veil of the scheme's background so the text keeps its contrast.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/sidecar"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	tcBgMaxBytes        = 16 << 20
	tcBgMaxDim          = 16384
	tcBgMaxPixels       = 64_000_000
	tcBgCacheMaxEntries = 8
)

var tcBgExtensions = []string{"jpg", "jpeg", "png", "webp"}

// tcBgVeil is how much of the scheme's background lies over the image.
const tcBgVeil = 0.75

func tcBgDir() string {
	dir := sidecar.DataDir()
	if dir == "" {
		d, err := os.UserConfigDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(d, "alma")
	}
	return filepath.Join(dir, "theme-backgrounds")
}

var (
	errTcBgTooLarge       = errors.New("image is larger than 16 MB")
	errTcBgInvalidPath    = errors.New("background image must be a local file path")
	errTcBgNotRegularFile = errors.New("background image must be a regular file")
	errTcBgTooLargeDim    = errors.New("image dimensions exceed safe limits")
)

func tcBgValidExt(path string) (string, bool) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	for _, e := range tcBgExtensions {
		if e == ext {
			return ext, true
		}
	}
	return "", false
}

// tcBgValidateLocalPath rejects URI schemes, UNC network paths, and null bytes
// so background loaders never trigger remote SMB/HTTP fetches or malformed OS opens.
func tcBgValidateLocalPath(path string) error {
	p := strings.TrimSpace(path)
	if p == "" || strings.ContainsRune(p, 0) {
		return errTcBgInvalidPath
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return errTcBgInvalidPath
	}
	low := strings.ToLower(p)
	if strings.Contains(low, "://") || strings.HasPrefix(low, "data:") || strings.HasPrefix(low, "blob:") {
		return errTcBgInvalidPath
	}
	return nil
}

// tcBgReadImageFile safely reads a local regular image file up to tcBgMaxBytes
// and validates its header dimensions before pixel decoding to block
// decompression bombs and special-file hangs (FIFOs, /dev/zero, directories).
func tcBgReadImageFile(src string) ([]byte, string, error) {
	if err := tcBgValidateLocalPath(src); err != nil {
		return nil, "", err
	}
	ext, ok := tcBgValidExt(src)
	if !ok {
		return nil, "", errors.New("not a JPEG, PNG or WebP image")
	}
	f, err := os.Open(src)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	if !st.Mode().IsRegular() {
		return nil, "", errTcBgNotRegularFile
	}
	if st.Size() > tcBgMaxBytes {
		return nil, "", errTcBgTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, tcBgMaxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > tcBgMaxBytes {
		return nil, "", errTcBgTooLarge
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > tcBgMaxDim || cfg.Height > tcBgMaxDim ||
		int64(cfg.Width)*int64(cfg.Height) > tcBgMaxPixels {
		return nil, "", errTcBgTooLargeDim
	}
	return data, ext, nil
}

// tcBgImport copies src into the backgrounds folder, named by its content
// so the same picture picked twice is kept once, and returns the copy.
func tcBgImport(src string) (string, error) {
	data, ext, err := tcBgReadImageFile(src)
	if err != nil {
		return "", err
	}
	bm, err := ui.DecodeBitmap(data)
	if err != nil {
		return "", err
	}
	bm.ReleasePixels()
	dir := tcBgDir()
	if dir == "" {
		return "", errors.New("no data folder")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	dst := filepath.Join(dir, hex.EncodeToString(sum[:8])+"."+ext)
	if _, err := os.Stat(dst); err == nil {
		tcBgCacheForgetNil(dst)
		return dst, nil
	}
	tmp, err := os.CreateTemp(dir, ".bg-*")
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		os.Remove(tmp.Name())
		if _, statErr := os.Stat(dst); statErr == nil {
			tcBgCacheForgetNil(dst)
			return dst, nil
		}
		return "", err
	}
	tcBgCacheForgetNil(dst)
	return dst, nil
}

// tcBgCache holds decoded backgrounds by path, decoded off the main
// thread; a path that fails to load stays nil. Bounded by LRU eviction so
// switching wallpapers cannot retain decoded buffers indefinitely.
var tcBgCache = struct {
	sync.Mutex
	bm      map[string]*ui.Bitmap
	loading map[string]bool
	used    map[string]uint64
	seq     uint64
}{bm: map[string]*ui.Bitmap{}, loading: map[string]bool{}, used: map[string]uint64{}}

func tcBgCacheForgetNil(path string) {
	if path == "" {
		return
	}
	c := &tcBgCache
	c.Lock()
	if bm, ok := c.bm[path]; ok && bm == nil {
		delete(c.bm, path)
		delete(c.used, path)
	}
	c.Unlock()
}

func tcBgCacheEvictLocked(keep string) {
	c := &tcBgCache
	for len(c.bm) > tcBgCacheMaxEntries {
		var victim string
		var victimUsed uint64
		victimNil := false
		for k, bm := range c.bm {
			if k == keep {
				continue
			}
			isNil := bm == nil
			u := c.used[k]
			if victim == "" || (isNil && !victimNil) || (isNil == victimNil && u < victimUsed) {
				victim, victimUsed, victimNil = k, u, isNil
			}
		}
		if victim == "" {
			return
		}
		delete(c.bm, victim)
		delete(c.used, victim)
	}
}

// tcBgBitmap is path's decoded picture, or nil while it loads (redraw
// asks for a frame once it has).
func tcBgBitmap(path string, redraw func()) *ui.Bitmap {
	if path == "" {
		return nil
	}
	c := &tcBgCache
	c.Lock()
	defer c.Unlock()
	if c.used == nil {
		c.used = map[string]uint64{}
	}
	if bm, ok := c.bm[path]; ok {
		c.seq++
		c.used[path] = c.seq
		return bm
	}
	if err := tcBgValidateLocalPath(path); err != nil {
		return nil
	}
	if _, ok := tcBgValidExt(path); !ok {
		return nil
	}
	if c.loading[path] {
		return nil
	}
	c.loading[path] = true
	go func() {
		var bm *ui.Bitmap
		if data, _, err := tcBgReadImageFile(path); err == nil {
			bm, _ = ui.DecodeBitmap(data)
			if bm != nil {
				bm.ReleasePixelsOnUpload()
			}
		}
		c.Lock()
		if c.used == nil {
			c.used = map[string]uint64{}
		}
		c.seq++
		c.bm[path], c.loading[path], c.used[path] = bm, false, c.seq
		tcBgCacheEvictLocked(path)
		c.Unlock()
		if bm != nil && redraw != nil {
			redraw()
		}
	}()
	return nil
}

// tcBackground is the background image of the scheme showing, or nil.
func (a *App) tcBackground(p *theme.Palette) *ui.Bitmap {
	if p == nil {
		return nil
	}
	path := a.tcStyleOf(a.tcSchemeName(p.Dark)).bg
	if path == "" {
		return nil
	}
	return tcBgBitmap(path, func() { a.update(func() {}) })
}

// tcBgPaint has pane wear the scheme's background image, if it has one.
func (a *App) tcBgPaint(pane ui.Element, p *theme.Palette) {
	bm := a.tcBackground(p)
	if bm == nil {
		return
	}
	veil := p.Background.Alpha(tcBgVeil)
	pane.Draw(func(pt *ui.Painter, r ui.Rect) {
		pt.Image(bm, r, ui.Cover)
		pt.Fill(r, veil, 0)
	})
}
