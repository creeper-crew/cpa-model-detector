#include "bridge.h"
static cliproxy_host_api host_api;
int bridge_init(const cliproxy_host_api* host,cliproxy_plugin_api* plugin) {
 if(!host || !plugin || host->abi_version!=1 || !host->call || !host->free_buffer) return 1;
 host_api=*host;
 plugin->abi_version=1;
 plugin->call=cliproxyPluginCall;
 plugin->free_buffer=cliproxyPluginFree;
 plugin->shutdown=cliproxyPluginShutdown;
 return 0;
}
int bridge_call(const char* m,const uint8_t* b,size_t n,cliproxy_buffer* out){if(!host_api.call)return 1;return host_api.call(host_api.host_ctx,m,b,n,out);}
void bridge_free(void* p,size_t n){if(p && host_api.free_buffer)host_api.free_buffer(p,n);}
