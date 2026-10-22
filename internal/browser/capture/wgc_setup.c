//go:build windows && cgo

#include "wgc_private.h"

int wgc_setup(wgc_state* s) {
 IGraphicsCaptureSessionStatics* support=NULL;
 HRESULT hr=wgc_factory(L"Windows.Graphics.Capture.GraphicsCaptureSession",&IID_IGraphicsCaptureSessionStatics,(void**)&support);
 if(FAILED(hr)) return wgc_fail(s,"capture_support_factory",hr);
 boolean supported=0;
 hr=IGraphicsCaptureSessionStatics_IsSupported(support,&supported);
 wgc_release(support);
 if(FAILED(hr) || !supported) return wgc_fail(s,"capture_unsupported",FAILED(hr)?hr:E_NOTIMPL);
 hr=D3D11CreateDevice(NULL,D3D_DRIVER_TYPE_HARDWARE,NULL,D3D11_CREATE_DEVICE_BGRA_SUPPORT,NULL,0,D3D11_SDK_VERSION,&s->device,NULL,&s->context);
 s->out->hardware_device_hr=(int32_t)hr;s->out->driver_type=1;
 if(FAILED(hr)) {
  wgc_release(s->context);wgc_release(s->device);s->context=NULL;s->device=NULL;
  s->out->driver_type=2;
  hr=D3D11CreateDevice(NULL,D3D_DRIVER_TYPE_WARP,NULL,D3D11_CREATE_DEVICE_BGRA_SUPPORT,NULL,0,D3D11_SDK_VERSION,&s->device,NULL,&s->context);
 }
 if(FAILED(hr)) return wgc_fail(s,"d3d_device",hr);
 IDXGIDevice* dxgi=NULL;
 hr=ID3D11Device_QueryInterface(s->device,&IID_IDXGIDevice,(void**)&dxgi);
 if(FAILED(hr)) return wgc_fail(s,"dxgi_device",hr);
 IInspectable* wrapped=NULL;
 hr=CreateDirect3D11DeviceFromDXGIDevice(dxgi,&wrapped);
 wgc_release(dxgi);
 if(FAILED(hr)) return wgc_fail(s,"winrt_device_wrap",hr);
 hr=IInspectable_QueryInterface(wrapped,&IID_IDirect3DDevice,(void**)&s->winrt_device);
 wgc_release(wrapped);
 if(FAILED(hr)) return wgc_fail(s,"winrt_device_interface",hr);
 IGraphicsCaptureItemInterop* interop=NULL;
 hr=wgc_factory(L"Windows.Graphics.Capture.GraphicsCaptureItem",&IID_IGraphicsCaptureItemInterop,(void**)&interop);
 if(FAILED(hr)) return wgc_fail(s,"capture_item_factory",hr);
 hr=IGraphicsCaptureItemInterop_CreateForWindow(interop,s->shell,&IID_IGraphicsCaptureItem,(void**)&s->item);
 wgc_release(interop);
 if(FAILED(hr)) return wgc_fail(s,"capture_item_window",hr);
 hr=IGraphicsCaptureItem_get_Size(s->item,&s->size);
 if(FAILED(hr)) return wgc_fail(s,"capture_item_size",hr);
 if(!wgc_geometry_align(s,&s->out->before,s->size.Width,s->size.Height)) return 0;
 IDirect3D11CaptureFramePoolStatics2* factory=NULL;
 hr=wgc_factory(L"Windows.Graphics.Capture.Direct3D11CaptureFramePool",&IID_IDirect3D11CaptureFramePoolStatics2,(void**)&factory);
 if(FAILED(hr)) return wgc_fail(s,"frame_pool_factory",hr);
 hr=IDirect3D11CaptureFramePoolStatics2_CreateFreeThreaded(factory,s->winrt_device,DirectXPixelFormat_B8G8R8A8UIntNormalized,2,s->size,&s->pool);
 wgc_release(factory);
 if(FAILED(hr)) return wgc_fail(s,"frame_pool_create",hr);
 hr=IDirect3D11CaptureFramePool_CreateCaptureSession(s->pool,s->item,&s->session);
 if(FAILED(hr)) return wgc_fail(s,"capture_session_create",hr);
 IGraphicsCaptureSession2* session2=NULL;
 hr=IGraphicsCaptureSession_QueryInterface(s->session,&IID_IGraphicsCaptureSession2,(void**)&session2);
 if(SUCCEEDED(hr)) {
  hr=IGraphicsCaptureSession2_put_IsCursorCaptureEnabled(session2,0);
  wgc_release(session2);
  if(FAILED(hr)) return wgc_fail(s,"os_cursor_exclusion",hr);
  s->out->cursor_excluded=1;
 } else if(hr!=E_NOINTERFACE) return wgc_fail(s,"cursor_session_interface",hr);
 LARGE_INTEGER counter,frequency;
 if(!QueryPerformanceCounter(&counter) || !QueryPerformanceFrequency(&frequency) || frequency.QuadPart<=0)
  return wgc_fail(s,"session_timestamp",E_FAIL);
 s->out->session_start=(counter.QuadPart/frequency.QuadPart)*10000000+
     ((counter.QuadPart%frequency.QuadPart)*10000000)/frequency.QuadPart;
 hr=IGraphicsCaptureSession_StartCapture(s->session);
 if(FAILED(hr)) return wgc_fail(s,"capture_start",hr);
 return 1;
}
