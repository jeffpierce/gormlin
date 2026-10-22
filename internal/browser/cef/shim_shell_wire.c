//go:build windows || darwin || linux

#include "shim_internal.h"

#include <stdint.h>

#define SHELL_WIRE_MAGIC 0x53484c31u

typedef struct {
  uint32_t magic, renderer_len, context_len, body_len;
} shell_wire_header_t;

cef_process_message_t* shim_shell_wire_build(const char* name,
    const unsigned short* renderer, int renderer_len,
    const unsigned short* context, int context_len,
    const unsigned short* body, int body_len) {
  unsigned short name16[64];
  cef_string_t cef_name;
  cef_shared_process_message_builder_t* builder;
  cef_process_message_t* message;
  shell_wire_header_t header;
  unsigned char* mem;
  size_t i, n, bytes;
  if (name == NULL || renderer_len <= 0 || renderer_len > 128 ||
      context_len <= 0 || context_len > 128 || body_len < 0 ||
      body_len > SHELL_MAX_UNITS || renderer == NULL || context == NULL ||
      (body_len > 0 && body == NULL)) return NULL;
  n = strlen(name);
  if (n >= 64 || p_cef_shared_message_builder_create == NULL) return NULL;
  for (i = 0; i < n; i++) name16[i] = (unsigned short)name[i];
  shim_set_str(&cef_name, name16, (int)n);
  bytes = sizeof(header) + 2u * ((size_t)renderer_len +
                                 (size_t)context_len + (size_t)body_len);
  builder = p_cef_shared_message_builder_create(&cef_name, bytes);
  if (builder == NULL || !builder->is_valid(builder) ||
      builder->size(builder) != bytes || builder->memory(builder) == NULL) {
    if (builder != NULL) builder->base.release(&builder->base);
    return NULL;
  }
  mem = (unsigned char*)builder->memory(builder);
  header.magic = SHELL_WIRE_MAGIC;
  header.renderer_len = (uint32_t)renderer_len;
  header.context_len = (uint32_t)context_len;
  header.body_len = (uint32_t)body_len;
  memcpy(mem, &header, sizeof(header));
  mem += sizeof(header);
  memcpy(mem, renderer, (size_t)renderer_len * 2u);
  mem += (size_t)renderer_len * 2u;
  memcpy(mem, context, (size_t)context_len * 2u);
  mem += (size_t)context_len * 2u;
  if (body_len > 0) memcpy(mem, body, (size_t)body_len * 2u);
  message = builder->build(builder);
  builder->base.release(&builder->base);
  return message;
}

int shim_shell_wire_read(cef_process_message_t* message, shell_wire_view_t* out) {
  const shell_wire_header_t* header;
  const unsigned char* mem;
  size_t expected;
  if (out == NULL || message == NULL ||
      message->get_shared_memory_region == NULL) return 0;
  memset(out, 0, sizeof(*out));
  out->region = message->get_shared_memory_region(message);
  if (out->region == NULL || !out->region->is_valid(out->region) ||
      out->region->size(out->region) < sizeof(*header)) goto invalid;
  mem = (const unsigned char*)out->region->memory(out->region);
  if (mem == NULL) goto invalid;
  header = (const shell_wire_header_t*)mem;
  if (header->magic != SHELL_WIRE_MAGIC || header->renderer_len == 0 ||
      header->renderer_len > 128 || header->context_len == 0 ||
      header->context_len > 128 || header->body_len > SHELL_MAX_UNITS)
    goto invalid;
  expected = sizeof(*header) + 2u * ((size_t)header->renderer_len +
            (size_t)header->context_len + (size_t)header->body_len);
  if (out->region->size(out->region) != expected) goto invalid;
  mem += sizeof(*header);
  out->renderer = (const unsigned short*)mem;
  mem += (size_t)header->renderer_len * 2u;
  out->context = (const unsigned short*)mem;
  mem += (size_t)header->context_len * 2u;
  out->body = (const unsigned short*)mem;
  out->renderer_len = (int)header->renderer_len;
  out->context_len = (int)header->context_len;
  out->body_len = (int)header->body_len;
  return 1;
invalid:
  shim_shell_wire_release(out);
  return 0;
}

void shim_shell_wire_release(shell_wire_view_t* view) {
  if (view == NULL) return;
  if (view->region != NULL) view->region->base.release(&view->region->base);
  memset(view, 0, sizeof(*view));
}
