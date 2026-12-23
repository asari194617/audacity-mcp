//go:build darwin && cgo

#import <AVFoundation/AVFoundation.h>
#include "native.h"

static AVAudioPlayer *playerFor(uintptr_t player) {
    return (AVAudioPlayer *)player;
}

uintptr_t transport_open(const void *data, size_t length) {
    @autoreleasepool {
        NSData *bytes = [NSData dataWithBytes:data length:length];
        AVAudioPlayer *player = [[AVAudioPlayer alloc] initWithData:bytes fileTypeHint:AVFileTypeWAVE error:NULL];
        return (uintptr_t)player;
    }
}

void transport_close(uintptr_t player) {
    @autoreleasepool {
        [playerFor(player) stop];
        [playerFor(player) release];
    }
}

int transport_play(uintptr_t player) {
    @autoreleasepool {
        return [playerFor(player) play];
    }
}

void transport_pause(uintptr_t player) {
    @autoreleasepool {
        [playerFor(player) pause];
    }
}

void transport_seek(uintptr_t player, double seconds) {
    @autoreleasepool {
        playerFor(player).currentTime = seconds;
    }
}

void transport_loop(uintptr_t player, int loop) {
    @autoreleasepool {
        playerFor(player).numberOfLoops = loop ? -1 : 0;
    }
}

double transport_position(uintptr_t player) {
    @autoreleasepool {
        return playerFor(player).currentTime;
    }
}

int transport_playing(uintptr_t player) {
    @autoreleasepool {
        return playerFor(player).playing;
    }
}
