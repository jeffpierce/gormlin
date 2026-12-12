//go:build ceftrustedinput && windows

package cef

/*
#include <windows.h>
#include "shim.h"
#include <stdlib.h>
#include <string.h>
#ifndef PW_RENDERFULLCONTENT
#define PW_RENDERFULLCONTENT 0x00000002
#endif

static int witness_print_window(uintptr_t raw, unsigned char** pixels, int* width, int* height, int* visible, int* failure) {
  HWND hwnd = (HWND)raw;
  RECT rect = {0};
  if (!IsWindow(hwnd)) { *failure = 1; return 0; }
  if (!GetWindowRect(hwnd, &rect)) { *failure = 2; return 0; }
  *visible = IsWindowVisible(hwnd) != 0;
  *width = rect.right - rect.left; *height = rect.bottom - rect.top;
  if (*width < 1 || *height < 1 || *width > 16384 || *height > 16384) { *failure = 3; return 0; }
  HDC screen = GetDC(NULL), memory = NULL; HBITMAP bitmap = NULL; HGDIOBJ old = NULL;
  if (!screen) { *failure = 4; return 0; }
  memory = CreateCompatibleDC(screen); bitmap = CreateCompatibleBitmap(screen, *width, *height);
  if (!memory || !bitmap) { *failure = 5; goto done; }
  old = SelectObject(memory, bitmap);
  if (!PrintWindow(hwnd, memory, PW_RENDERFULLCONTENT)) { *failure = 6; goto done; }
  BITMAPINFO info = {0}; info.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
  info.bmiHeader.biWidth = *width; info.bmiHeader.biHeight = -*height;
  info.bmiHeader.biPlanes = 1; info.bmiHeader.biBitCount = 32; info.bmiHeader.biCompression = BI_RGB;
  *pixels = (unsigned char*)malloc((size_t)*width * (size_t)*height * 4);
  if (!*pixels || GetDIBits(memory, bitmap, 0, (UINT)*height, *pixels, &info, DIB_RGB_COLORS) != *height) {
    free(*pixels); *pixels = NULL; *failure = 7; goto done;
  }
  SelectObject(memory, old); old = NULL;
  DeleteObject(bitmap); bitmap = NULL; DeleteDC(memory); memory = NULL; ReleaseDC(NULL, screen);
  *failure = 0;
  return 1;
done:
  if (old) SelectObject(memory, old);
  if (bitmap) DeleteObject(bitmap);
  if (memory) DeleteDC(memory);
  ReleaseDC(NULL, screen);
  return 0;
}
*/
import "C"

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"unsafe"
)

func (h *Host) PrintHiddenWindowForWitness(ctx context.Context, handle Handle) ([]byte, bool, uint64, error) {
	target, err := h.rendererCaptureTarget(ctx, handle)
	if err != nil {
		return nil, false, 0, err
	}
	var pixels *C.uchar
	var width, height, visible, failure C.int
	if C.witness_print_window(C.uintptr_t(target.view), &pixels, &width, &height, &visible, &failure) == 0 {
		return nil, visible != 0, target.view, fmt.Errorf("PrintWindow failed: target_hwnd=0x%x stage=%d: %w", target.view, int(failure), os.ErrInvalid)
	}
	defer C.free(unsafe.Pointer(pixels))
	raw := C.GoBytes(unsafe.Pointer(pixels), C.int(width*height*4))
	img := image.NewRGBA(image.Rect(0, 0, int(width), int(height)))
	for i := 0; i < len(raw); i += 4 {
		img.SetRGBA((i/4)%int(width), (i/4)/int(width), color.RGBA{R: raw[i+2], G: raw[i+1], B: raw[i], A: 255})
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		return nil, visible != 0, target.view, err
	}
	return encoded.Bytes(), visible != 0, target.view, nil
}
