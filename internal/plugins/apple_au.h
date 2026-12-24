#include <stdint.h>

typedef struct MCPAU MCPAU;

typedef struct {
    uint32_t id;
    float minimum;
    float maximum;
    float defaultValue;
    uint32_t unit;
    int writable;
    char name[256];
} MCPAUParameter;

typedef struct {
    int32_t number;
    char name[256];
} MCPAUPreset;

int32_t mcp_au_open(uint32_t manufacturer, uint32_t subtype, double rate, uint32_t channels, MCPAU **out);
void mcp_au_close(MCPAU *host);
int32_t mcp_au_parameter_count(MCPAU *host, uint32_t *count);
int32_t mcp_au_parameters(MCPAU *host, MCPAUParameter *parameters, uint32_t count);
int32_t mcp_au_presets(MCPAU *host, MCPAUPreset *presets, uint32_t capacity, uint32_t *count);
int32_t mcp_au_set_preset(MCPAU *host, int32_t number);
int32_t mcp_au_set_parameter(MCPAU *host, uint32_t id, float value);
int32_t mcp_au_render(MCPAU *host, float *samples, uint32_t frames);
