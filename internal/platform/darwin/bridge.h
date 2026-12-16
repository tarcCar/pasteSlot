#ifndef PASTESLOT_MACOS_BRIDGE_H
#define PASTESLOT_MACOS_BRIDGE_H
#include <stdint.h>
#include <stddef.h>
typedef struct ps_state ps_state;
typedef struct { int32_t pid; double launch; } ps_process;
typedef struct { char *bytes; size_t length; int present; int64_t count; } ps_snapshot;
ps_state *ps_create(uintptr_t handle);
void ps_destroy(ps_state *s);
int ps_register(ps_state *s, uint32_t id, uint32_t key, uint32_t mods);
int ps_unregister(ps_state *s, uint32_t id);
int ps_start_tray(ps_state *s, uint32_t mask);
int ps_stop_tray(ps_state *s);
void ps_permissions(int request, int *trusted, int *posting);
int ps_front(ps_process *p);
int ps_activate(ps_process p);
int ps_read_board(ps_snapshot *snap);
int ps_write_board(int64_t expected, const char *bytes, size_t length, int present, int64_t *written);
int ps_command_characters(uint16_t *characters);
int ps_post_paste(ps_process p, int64_t count, uint16_t key);
#endif

int ps_login_status(void);
int ps_login_set(int enabled);
