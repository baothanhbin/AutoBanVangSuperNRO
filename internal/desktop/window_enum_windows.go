//go:build windows

package desktop

import (
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	enumWinMu        sync.Mutex
	findWinTargetPID int
	findWinPrimary   uintptr
	findWinFallback  uintptr
	findWinCallback  = syscall.NewCallback(enumFindMainWindowProc)
	crashDlgCallback = syscall.NewCallback(enumCloseCrashDialogsProc)
)

func enumFindMainWindowProc(hwnd uintptr, lparam uintptr) uintptr {
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return 1
	}
	var wpid uint32
	_, _, _ = procGetWindowThreadProcID.Call(hwnd, uintptr(unsafe.Pointer(&wpid)))
	if int(wpid) != findWinTargetPID {
		return 1
	}
	var clsBuf [64]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
	cls := ""
	if n > 0 {
		cls = syscall.UTF16ToString(clsBuf[:n])
	}
	lowCls := strings.ToLower(cls)
	if strings.Contains(lowCls, "nroclient") {
		findWinPrimary = hwnd
		return 0
	}
	if strings.Contains(lowCls, "uac") || strings.Contains(lowCls, "ime") || strings.Contains(lowCls, "tooltip") {
		return 1
	}
	if findWinFallback == 0 {
		var r rect
		if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok != 0 {
			if (r.Right-r.Left) >= 100 && (r.Bottom-r.Top) >= 70 {
				findWinFallback = hwnd
			}
		}
	}
	return 1
}

// FindMainWindowByPID tìm đúng cửa sổ game chính (dùng callback singleton không rò rỉ slot Win32 khi chạy 24/7).
func FindMainWindowByPID(pid int) uintptr {
	if pid <= 0 {
		return 0
	}
	enumWinMu.Lock()
	defer enumWinMu.Unlock()
	findWinTargetPID = pid
	findWinPrimary = 0
	findWinFallback = 0
	_, _, _ = procEnumWindows.Call(findWinCallback, 0)
	if findWinPrimary != 0 {
		return findWinPrimary
	}
	return findWinFallback
}

// SetWindowTitle đổi tiêu đề cửa sổ game.
func SetWindowTitle(hwnd uintptr, title string) {
	if hwnd == 0 {
		return
	}
	p, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	_, _, _ = procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(p)))
}

// FocusWindow khôi phục và đưa cửa sổ game lên trên cùng.
func FocusWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procShowWindow.Call(hwnd, swRestore)
	_, _, _ = procSetForegroundWindow.Call(hwnd)
}

// ArrangeGrid tự xếp lưới tất cả cửa sổ game vừa khít WorkArea màn hình.
func ArrangeGrid(hwnds []uintptr, targetW, targetH int) {
	valid := make([]uintptr, 0, len(hwnds))
	for _, h := range hwnds {
		if h != 0 {
			vis, _, _ := procIsWindowVisible.Call(h)
			if vis != 0 {
				valid = append(valid, h)
			}
		}
	}
	if len(valid) == 0 {
		return
	}
	sort.Slice(valid, func(i, j int) bool { return valid[i] < valid[j] })

	var wa rect
	_, _, _ = procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	areaW := int(wa.Right - wa.Left)
	if areaW <= 0 {
		areaW = 1920
	}

	x := int(wa.Left)
	y := int(wa.Top)
	rowMaxH := 0

	for _, h := range valid {
		w := targetW
		ht := targetH
		var wr, cr rect
		if ok, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&wr))); ok != 0 {
			rw := int(wr.Right - wr.Left)
			rh := int(wr.Bottom - wr.Top)
			if w >= 120 && ht >= 90 {
				padW, padH := 16, 39
				if okC, _, _ := procGetClientRect.Call(h, uintptr(unsafe.Pointer(&cr))); okC != 0 {
					cw := int(cr.Right - cr.Left)
					ch := int(cr.Bottom - cr.Top)
					if rw > cw && rh > ch {
						padW = rw - cw
						padH = rh - ch
					}
				}
				w = targetW + padW
				ht = targetH + padH
			} else if rw > 100 && rh > 70 {
				w = rw
				ht = rh
			}
		}
		if x > int(wa.Left) && x+w > int(wa.Right) {
			x = int(wa.Left)
			y += rowMaxH
			rowMaxH = 0
		}
		_, _, _ = procMoveWindow.Call(h, uintptr(x), uintptr(y), uintptr(w), uintptr(ht), 1)
		x += w
		if ht > rowMaxH {
			rowMaxH = ht
		}
	}
}

func enumCloseCrashDialogsProc(hwnd uintptr, lparam uintptr) uintptr {
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return 1
	}
	var buf [256]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return 1
	}
	title := strings.ToLower(syscall.UTF16ToString(buf[:n]))
	if strings.Contains(title, "fatal error") {
		_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		return 1
	}
	if strings.Contains(title, "nroclient250.exe") {
		var clsBuf [64]uint16
		cn, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
		cls := ""
		if cn > 0 {
			cls = syscall.UTF16ToString(clsBuf[:cn])
		}
		if cls == "#32770" || strings.Contains(title, "application error") || strings.Contains(title, "stopped working") {
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		}
	}
	return 1
}

// CloseCrashDialogs đóng popup crash hệ thống (hộp thoại lỗi #32770 của client game).
func CloseCrashDialogs() {
	enumWinMu.Lock()
	defer enumWinMu.Unlock()
	_, _, _ = procEnumWindows.Call(crashDlgCallback, 0)
}
