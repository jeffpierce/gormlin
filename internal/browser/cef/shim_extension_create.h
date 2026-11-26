#ifndef GORMLIN_SHIM_EXTENSION_CREATE_H_
#define GORMLIN_SHIM_EXTENSION_CREATE_H_

void shim_extension_create_install(void* module);
#ifdef _WIN32
int shim_create_extension_page(void* parent);
#endif

#endif
