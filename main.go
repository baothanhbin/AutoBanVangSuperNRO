package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"auto-gom-vp/internal/desktop"
	"auto-gom-vp/internal/store"
)

const singleInstanceMutex = `Local\ModX_HTeam_AutoGomVP_SingleInstance`

func main() {
	backendMode := len(os.Args) > 1 && os.Args[1] == "--backend"
	exePath, _ := os.Executable()
	baseDir := filepath.Dir(exePath)
	if wd, err := os.Getwd(); err == nil {
		if _, err2 := os.Stat(filepath.Join(wd, "game")); err2 == nil {
			baseDir = wd
		}
	}
	_ = os.Chdir(baseDir)
	dataDir := filepath.Join(baseDir, "data")
	st, err := store.New(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "lỗi khởi tạo store: %v\n", err)
		os.Exit(1)
	}
	cfg := st.GetSettings()
	webURL := fmt.Sprintf("http://127.0.0.1:%d", cfg.WebPort)

	mutexHandle, acquired := desktop.AcquireSingleInstance(singleInstanceMutex)
	if !acquired {
		if !backendMode {
			desktop.FocusAppWindow()
		}
		return
	}
	defer desktop.ReleaseSingleInstance(mutexHandle)

	var srv *http.Server
	var app *App
	var quitOnce sync.Once
	quitDone := make(chan struct{})
	quitFn := func() {
		quitOnce.Do(func() {
			if app != nil {
				app.Shutdown()
			}
			if srv != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = srv.Shutdown(ctx)
				cancel()
			}
			close(quitDone)
		})
	}

	app = NewApp(st, dataDir, quitFn)
	if err := app.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "lỗi mở Socket IPC: %v\n", err)
		os.Exit(1)
	}

	addr := fmt.Sprintf("127.0.0.1:%d", cfg.WebPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "lỗi mở Web QLTK %s: %v\n", addr, err)
		app.Shutdown()
		os.Exit(1)
	}
	srv = &http.Server{Handler: app.BuildHandler()}
	go func() {
		_ = srv.Serve(ln)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		quitFn()
	}()
	if backendMode {
		<-quitDone
		return
	}

	uiDone := make(chan error, 1)
	go func() {
		time.Sleep(250 * time.Millisecond)
		uiDone <- desktop.RunAppWindow(webURL, filepath.Join(dataDir, "runtime"))
	}()

	select {
	case err := <-uiDone:
		if err != nil {
			fmt.Fprintf(os.Stderr, "lỗi cửa sổ QLTK: %v\n", err)
		}
		quitFn()
	case <-quitDone:
	}
}
