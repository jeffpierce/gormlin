//go:build windows && cgo

#include "wgc_private.h"

static int copy_crop(wgc_state* s,ID3D11Texture2D* source) {
 D3D11_TEXTURE2D_DESC desc;
 ID3D11Texture2D_GetDesc(source,&desc);
 if(desc.Format!=DXGI_FORMAT_B8G8R8A8_UNORM || desc.Width<(UINT)s->size.Width || desc.Height<(UINT)s->size.Height)
  return wgc_fail(s,"texture_format_or_size",E_INVALIDARG);
 wgc_rect crop=s->out->before.crop;
 int width=crop.right-crop.left,height=crop.bottom-crop.top;
 D3D11_TEXTURE2D_DESC staging={0};
 staging.Width=width;staging.Height=height;staging.MipLevels=1;staging.ArraySize=1;
 staging.Format=desc.Format;staging.SampleDesc.Count=1;staging.Usage=D3D11_USAGE_STAGING;staging.CPUAccessFlags=D3D11_CPU_ACCESS_READ;
 HRESULT hr=ID3D11Device_CreateTexture2D(s->device,&staging,NULL,&s->staging);
 if(FAILED(hr)) return wgc_fail(s,"staging_texture",hr);
 D3D11_BOX box={(UINT)crop.left,(UINT)crop.top,0,(UINT)crop.right,(UINT)crop.bottom,1};
 ID3D11DeviceContext_CopySubresourceRegion(s->context,(ID3D11Resource*)s->staging,0,0,0,0,(ID3D11Resource*)source,0,&box);
 ID3D11DeviceContext_Flush(s->context);
 D3D11_MAPPED_SUBRESOURCE mapped;
 do {
  if(!wgc_deadline(s)) return 0;
  hr=ID3D11DeviceContext_Map(s->context,(ID3D11Resource*)s->staging,0,D3D11_MAP_READ,D3D11_MAP_FLAG_DO_NOT_WAIT,&mapped);
  if(hr==DXGI_ERROR_WAS_STILL_DRAWING) Sleep(4);
 } while(hr==DXGI_ERROR_WAS_STILL_DRAWING);
 if(FAILED(hr)) return wgc_fail(s,"staging_map",hr);
 int ok=0;
 if(mapped.RowPitch<(UINT)width*4 || !mapped.pData) {wgc_fail(s,"staging_row_pitch",E_FAIL);goto unmap;}
 s->out->pixels=(unsigned char*)malloc((size_t)width*height*4);
 if(!s->out->pixels) {wgc_fail(s,"pixel_allocation",E_OUTOFMEMORY);goto unmap;}
 for(int y=0;y<height;y++) memcpy(s->out->pixels+(size_t)y*width*4,(unsigned char*)mapped.pData+(size_t)y*mapped.RowPitch,(size_t)width*4);
 s->out->width=width;s->out->height=height;ok=1;
unmap:
 ID3D11DeviceContext_Unmap(s->context,(ID3D11Resource*)s->staging,0);
 return ok;
}
int wgc_frame_read(wgc_state* s) {
 HRESULT hr;
 while(!s->frame) {
  if(!wgc_deadline(s)) return 0;
  hr=IDirect3D11CaptureFramePool_TryGetNextFrame(s->pool,&s->frame);
  if(FAILED(hr)) return wgc_fail(s,"frame_dequeue",hr);
  if(s->frame) {
   TimeSpan stamp;
   hr=IDirect3D11CaptureFrame_get_SystemRelativeTime(s->frame,&stamp);
   if(FAILED(hr) || stamp.Duration<=0) return wgc_fail(s,"frame_timestamp",FAILED(hr)?hr:E_FAIL);
   if(stamp.Duration<s->out->session_start) {
    wgc_close(s->frame);wgc_release(s->frame);s->frame=NULL;
   } else s->out->frame_time=stamp.Duration;
  }
  if(!s->frame) Sleep(4);
 }
 SizeInt32 size;
 hr=IDirect3D11CaptureFrame_get_ContentSize(s->frame,&size);
 if(FAILED(hr)) return wgc_fail(s,"frame_content_size",hr);
 if(size.Width!=s->size.Width || size.Height!=s->size.Height) return wgc_fail(s,"frame_resized",HRESULT_FROM_WIN32(ERROR_RETRY));
 IDirect3DSurface* surface=NULL;
 hr=IDirect3D11CaptureFrame_get_Surface(s->frame,&surface);
 if(FAILED(hr)) return wgc_fail(s,"frame_surface",hr);
 wgc_dxgi_access* access=NULL;
 hr=IDirect3DSurface_QueryInterface(surface,&wgc_iid_dxgi_access,(void**)&access);
 wgc_release(surface);
 if(FAILED(hr)) return wgc_fail(s,"surface_dxgi_access",hr);
 ID3D11Texture2D* texture=NULL;
 hr=access->lpVtbl->GetInterface(access,&IID_ID3D11Texture2D,(void**)&texture);
 wgc_release(access);
 if(FAILED(hr)) return wgc_fail(s,"surface_texture",hr);
 int ok=copy_crop(s,texture);
 wgc_release(texture);
 return ok;
}
