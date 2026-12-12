// The few libvlc calls VLCKit 3 does not wrap: handing each decoded picture to
// the app (FrameSink.swift) instead of drawing it into a view. MobileVLCKit's
// module leaves libvlc's own headers out, so they are declared here; the
// functions are in MobileVLCKit's binary.
#include <stdint.h>

typedef struct libvlc_instance_t libvlc_instance_t;
typedef struct libvlc_media_player_t libvlc_media_player_t;

libvlc_media_player_t *libvlc_media_player_new(libvlc_instance_t *instance);

typedef void *(*libvlc_video_lock_cb)(void *opaque, void **planes);
typedef void (*libvlc_video_unlock_cb)(void *opaque, void *picture, void *const *planes);
typedef void (*libvlc_video_display_cb)(void *opaque, void *picture);
typedef unsigned (*libvlc_video_format_cb)(void **opaque, char *chroma, unsigned *width, unsigned *height,
                                           unsigned *pitches, unsigned *lines);
typedef void (*libvlc_video_cleanup_cb)(void *opaque);

void libvlc_video_set_callbacks(libvlc_media_player_t *mp, libvlc_video_lock_cb lock,
                                libvlc_video_unlock_cb unlock, libvlc_video_display_cb display, void *opaque);
void libvlc_video_set_format_callbacks(libvlc_media_player_t *mp, libvlc_video_format_cb setup,
                                       libvlc_video_cleanup_cb cleanup);
