/* egl-es-shim.c: lets RustGIS's desktop build draw on an NVIDIA GPU through VirtualGL.
 *
 * RustGIS draws with wgpu, which asks EGL for a desktop OpenGL 3.3 context. VirtualGL returns
 * exactly 3.3 (other drivers return their newest version), wgpu 30 then stops with "Device(Lost)",
 * and with a newer desktop context the window stays black. With OpenGL ES it works, and wgpu uses ES
 * when EGL does not list "OpenGL" among its client APIs. So the libEGL that RustGIS itself loads is
 * this file: eglQueryString leaves "OpenGL" out, and every other symbol is VirtualGL's own (this
 * library links to libvglfaker.so, where dlsym finds them). Other callers get the real libEGL.
 *
 * rustgis-desktop preloads it, after vglrun has set up its own libraries.
 */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <link.h>
#include <string.h>

#define EGL_CLIENT_APIS 0x308D
#define SHIM "/opt/rustgis/lib/egl-es-shim.so"

typedef const char *(*query_fn)(void *display, int name);
typedef void *(*dlopen_fn)(const char *name, int flags);

const char *eglQueryString(void *display, int name) {
  static query_fn real;
  if (!real) {
    void *vgl = dlopen("libvglfaker.so", RTLD_NOW);
    if (vgl) real = (query_fn)dlsym(vgl, "eglQueryString");
    if (!real) return NULL;
  }
  return display && name == EGL_CLIENT_APIS ? "OpenGL_ES" : real(display, name);
}

void *dlopen(const char *name, int flags) {
  static dlopen_fn real;
  Dl_info caller;
  if (!real) real = (dlopen_fn)dlsym(RTLD_NEXT, "dlopen");
  if (name && !strncmp(name, "libEGL.so", 9) && dladdr(__builtin_return_address(0), &caller) &&
      caller.dli_fname && strstr(caller.dli_fname, "rustgis") && !strstr(caller.dli_fname, "shim"))
    return real(SHIM, RTLD_NOW);
  return real(name, flags);
}
