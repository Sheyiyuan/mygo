//go:build linux && !android && (amd64 || arm64 || loong64)

package mygo

import (
	"path/filepath"
	"strings"
	"syscall"

	"github.com/egoist/mygo/internal/linux"
	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/internal/zakochan"
)

func newBackend() platform.Backend {
	sel, lib, err := zakochan.SelectBackend()
	if sel == zakochan.SelectZakochan {
		if err != nil {
			return zakochan.NewWithError(err)
		}
		return zakochan.NewWithLib(lib)
	}
	return linux.New()
}

func isZakochanBackend() bool {
	_, ok := backend().(*zakochan.Backend)
	return ok
}

func systemFileManager() platform.FileManager {
	if isZakochanBackend() {
		return zakochan.FileManager{}
	}
	return linux.FileManager{}
}

func linkContentRules() {
	if isZakochanBackend() {
		return
	}
	linux.LinkContentRules()
}

func linkDownloadControls(progress platform.DownloadProgress) func(platform.Page, string, string, platform.DownloadAction) error {
	if isZakochanBackend() {
		return func(platform.Page, string, string, platform.DownloadAction) error {
			return platform.ErrUnsupported
		}
	}
	return linux.LinkDownloadControls(progress)
}

func linkNowPlaying() {
	if isZakochanBackend() {
		return
	}
	linux.LinkNowPlaying()
}

func linkNotificationImages() {
	if isZakochanBackend() {
		return
	}
	linux.LinkNotificationImages()
}

func linkMenuIcons() {
	if isZakochanBackend() {
		return
	}
	linux.LinkMenuIcons()
}

func linkContextMenus() {
	if isZakochanBackend() {
		return
	}
	linux.LinkContextMenus()
}

func linkFileChoosers() {
	if isZakochanBackend() {
		return
	}
	linux.LinkFileChoosers()
}

func linkDMABUFProbe() {
	if isZakochanBackend() {
		return
	}
	linux.LinkDMABUFProbe()
}

func linkTrays() {
	if isZakochanBackend() {
		return
	}
	linux.LinkTrays()
}

func openProxyStore(app platform.AppController, opts platform.DataStoreOptions) (platform.DataStore, error) {
	if isZakochanBackend() {
		return nil, platform.ErrUnsupported
	}
	return linux.NewProxyDataStore(app, opts)
}

func launchExecutable(path string, options platform.LaunchOptions, done func(error)) {
	if isZakochanBackend() {
		if strings.EqualFold(filepath.Ext(filepath.Clean(path)), ".desktop") {
			done(platform.Unsupported("mygo: a desktop entry cannot take launch options, use the executable path"))
			return
		}
		done(options.Start(path, &syscall.SysProcAttr{Setsid: true}, nil))
		return
	}
	done(linux.LaunchExecutable(path, options))
}

func supportsSessionProxy() bool {
	if isZakochanBackend() {
		return false
	}
	return true
}
