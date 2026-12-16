//go:build windows

package agentctrl

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
	smCXScreen        = 0
	smCYScreen        = 1

	biRGB        = 0
	dibRGBColors = 0
	srcCopy      = 0x00CC0020
	captureBlt   = 0x40000000
)

var (
	modUser32Screen        = windows.NewLazySystemDLL("user32.dll")
	procGetDC              = modUser32Screen.NewProc("GetDC")
	procReleaseDC          = modUser32Screen.NewProc("ReleaseDC")
	procGetSystemMetrics   = modUser32Screen.NewProc("GetSystemMetrics")
	modGdi32Screen         = windows.NewLazySystemDLL("gdi32.dll")
	procCreateCompatibleDC = modGdi32Screen.NewProc("CreateCompatibleDC")
	procDeleteDC           = modGdi32Screen.NewProc("DeleteDC")
	procCreateDIBSection   = modGdi32Screen.NewProc("CreateDIBSection")
	procSelectObject       = modGdi32Screen.NewProc("SelectObject")
	procDeleteObject       = modGdi32Screen.NewProc("DeleteObject")
	procBitBlt             = modGdi32Screen.NewProc("BitBlt")
)

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	BmiHeader bitmapInfoHeader
	BmiColors [1]uint32
}

func virtualScreenBounds() (x, y, w, h int) {
	vx, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	vy, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vw, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
	vh, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)
	x, y, w, h = int(int32(vx)), int(int32(vy)), int(int32(vw)), int(int32(vh))
	if w <= 0 || h <= 0 {
		sw, _, _ := procGetSystemMetrics.Call(smCXScreen)
		sh, _, _ := procGetSystemMetrics.Call(smCYScreen)
		return 0, 0, max(1, int(int32(sw))), max(1, int(int32(sh)))
	}
	return x, y, w, h
}

func clipRegion(r *CaptureRegion, b CaptureRegion) (CaptureRegion, error) {
	if r == nil {
		return b, nil
	}
	if r.Width <= 0 || r.Height <= 0 || r.X > math.MaxInt-r.Width || r.Y > math.MaxInt-r.Height {
		return CaptureRegion{}, fmt.Errorf("参数错误: region 尺寸或坐标无效")
	}
	x, y := max(b.X, r.X), max(b.Y, r.Y)
	right, bottom := min(b.X+b.Width, r.X+r.Width), min(b.Y+b.Height, r.Y+r.Height)
	if right <= x || bottom <= y {
		return CaptureRegion{}, fmt.Errorf("OUT_OF_BOUNDS: 截屏区域超出屏幕范围")
	}
	return CaptureRegion{x, y, right - x, bottom - y}, nil
}

func captureScreen(p ScreenCaptureParams) (*ScreenCaptureResult, error) {
	vx, vy, vw, vh := virtualScreenBounds()

	actual, err := clipRegion(p.Region, CaptureRegion{vx, vy, vw, vh})
	if err != nil {
		return nil, err
	}
	capX, capY, capW, capH := actual.X, actual.Y, actual.Width, actual.Height
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, fmt.Errorf("GetDC(0) 失败")
	}
	defer procReleaseDC.Call(0, screenDC)

	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC 失败")
	}
	defer procDeleteDC.Call(memDC)

	var bi bitmapInfo
	bi.BmiHeader = bitmapInfoHeader{
		BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:       int32(capW),
		BiHeight:      -int32(capH), // top-down DIB
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: biRGB,
	}

	var bitsPtr unsafe.Pointer
	hBmp, _, _ := procCreateDIBSection.Call(
		memDC,
		uintptr(unsafe.Pointer(&bi)),
		dibRGBColors,
		uintptr(unsafe.Pointer(&bitsPtr)),
		0,
		0,
	)
	if hBmp == 0 || bitsPtr == nil {
		return nil, fmt.Errorf("CreateDIBSection 失败")
	}
	defer procDeleteObject.Call(hBmp)

	oldObj, _, _ := procSelectObject.Call(memDC, hBmp)
	defer procSelectObject.Call(memDC, oldObj)

	ok, _, err := procBitBlt.Call(
		memDC,
		0, 0,
		uintptr(capW), uintptr(capH),
		screenDC,
		uintptr(capX), uintptr(capY),
		srcCopy|captureBlt,
	)
	if ok == 0 {
		return nil, fmt.Errorf("BitBlt 截屏失败: %w", err)
	}

	totalBytes := capW * capH * 4
	src := unsafe.Slice((*byte)(bitsPtr), totalBytes)

	img := image.NewRGBA(image.Rect(0, 0, capW, capH))
	dst := img.Pix
	for i := 0; i < totalBytes; i += 4 {
		dst[i+0] = src[i+2] // R
		dst[i+1] = src[i+1] // G
		dst[i+2] = src[i+0] // B
		dst[i+3] = 0xFF     // A
	}

	if p.MaxWidth > 0 && capW > p.MaxWidth {
		targetW := p.MaxWidth
		targetH := max(1, int(math.Round(float64(capH)*float64(targetW)/float64(capW))))
		img = downscaleBilinearRGBA(img, targetW, targetH)
	}

	format := strings.ToLower(strings.TrimSpace(p.Format))
	if format != "png" {
		format = "jpeg"
	}
	quality := p.Quality
	if quality <= 0 || quality > 100 {
		quality = 80
	}

	var outBuf bytes.Buffer
	var mimeType string
	if format == "png" {
		mimeType = "image/png"
		if err := png.Encode(&outBuf, img); err != nil {
			return nil, fmt.Errorf("PNG 编码失败: %w", err)
		}
	} else {
		mimeType = "image/jpeg"
		if err := jpeg.Encode(&outBuf, img, &jpeg.Options{Quality: quality}); err != nil {
			return nil, fmt.Errorf("JPEG 编码失败: %w", err)
		}
	}

	b := img.Bounds()
	return &ScreenCaptureResult{
		Requested: p.Region, Actual: &actual,
		Width:        b.Dx(),
		Height:       b.Dy(),
		ScreenWidth:  vw,
		ScreenHeight: vh,
		Format:       format,
		MimeType:     mimeType,
		DataBase64:   base64.StdEncoding.EncodeToString(outBuf.Bytes()),
	}, nil
}

func downscaleBilinearRGBA(src *image.RGBA, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))

	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)

	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*scaleY - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(sy)
		y1 := y0 + 1
		if y1 >= srcH {
			y1 = srcH - 1
		}
		fy := sy - float64(y0)
		wy0 := 1.0 - fy
		wy1 := fy

		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*scaleX - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(sx)
			x1 := x0 + 1
			if x1 >= srcW {
				x1 = srcW - 1
			}
			fx := sx - float64(x0)
			wx0 := 1.0 - fx
			wx1 := fx

			o00 := y0*src.Stride + x0*4
			o10 := y0*src.Stride + x1*4
			o01 := y1*src.Stride + x0*4
			o11 := y1*src.Stride + x1*4
			do := y*dst.Stride + x*4

			for c := 0; c < 3; c++ {
				v := (float64(src.Pix[o00+c])*wx0+float64(src.Pix[o10+c])*wx1)*wy0 +
					(float64(src.Pix[o01+c])*wx0+float64(src.Pix[o11+c])*wx1)*wy1
				dst.Pix[do+c] = uint8(math.Round(v))
			}
			dst.Pix[do+3] = 0xFF
		}
	}
	return dst
}
