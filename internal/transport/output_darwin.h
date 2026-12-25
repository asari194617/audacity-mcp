#include <stdint.h>

typedef struct RoutedPlayback RoutedPlayback;
char *transport_output_devices(void);
RoutedPlayback *transport_output_open(const char *uid, int rate, int channels,
    const int32_t *routing, int64_t frames, int32_t *status);
float *transport_output_pcm(RoutedPlayback *output);
void transport_output_close(RoutedPlayback *output);
int32_t transport_output_start(RoutedPlayback *output, int64_t lead_ns);
void transport_output_pause(RoutedPlayback *output);
void transport_output_seek(RoutedPlayback *output, double seconds);
void transport_output_loop(RoutedPlayback *output, int loop);
double transport_output_position(RoutedPlayback *output);
int transport_output_playing(RoutedPlayback *output);
int32_t transport_output_check(RoutedPlayback *output);
