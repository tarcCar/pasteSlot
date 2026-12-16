#ifndef PASTESLOT_MACOS_PROBE_BRIDGE_H
#define PASTESLOT_MACOS_PROBE_BRIDGE_H
void runProbe(void);
// Test support uses a uniquely named pasteboard, never the general board.
int probeTestPlainTextWrite(void);
#endif
