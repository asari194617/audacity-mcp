#include <stddef.h>
#include <stdint.h>

uintptr_t transport_open(const void *data, size_t length);
void transport_close(uintptr_t player);
int transport_play(uintptr_t player);
void transport_pause(uintptr_t player);
void transport_seek(uintptr_t player, double seconds);
void transport_loop(uintptr_t player, int loop);
double transport_position(uintptr_t player);
int transport_playing(uintptr_t player);
