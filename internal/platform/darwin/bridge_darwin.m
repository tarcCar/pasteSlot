//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <Carbon/Carbon.h>
#import <CoreGraphics/CoreGraphics.h>
#import <dispatch/dispatch.h>
#include <pthread.h>
#include <stdlib.h>
#include <limits.h>
#include <unistd.h>
#include "bridge.h"
#include "_cgo_export.h"

struct ps_state {
    uintptr_t handle;
    UInt32 signature;
    EventHandlerRef handler;
    EventHotKeyRef keys[3];
    NSStatusItem *status;
    id menuTarget;
};

// AppKit and Carbon resources are always accessed on the main thread. The
// caller must keep the application's main event loop running during operations.
static void onMain(dispatch_block_t block) {
    if (pthread_main_np()) { @autoreleasepool { block(); } }
    else { dispatch_sync(dispatch_get_main_queue(), ^{ @autoreleasepool { block(); } }); }
}

static ps_process frontProcess(void) {
    ps_process p = {0, 0};
    NSRunningApplication *app = [[NSWorkspace sharedWorkspace] frontmostApplication];
    if (!app || [app isTerminated] || [app processIdentifier] == getpid() || ![app launchDate]) return p;
    p.pid = [app processIdentifier];
    p.launch = [[app launchDate] timeIntervalSinceReferenceDate];
    if (p.pid <= 0 || p.launch <= 0) { p.pid = 0; p.launch = 0; }
    return p;
}

static OSStatus hotkeyHandler(EventHandlerCallRef next, EventRef event, void *data) {
    (void)next;
    ps_state *s = data;
    EventHotKeyID key = {0};
    if (!s->handle || GetEventParameter(event, kEventParamDirectObject, typeEventHotKeyID,
        NULL, sizeof(key), NULL, &key) != noErr || key.signature != s->signature ||
        key.id < 1 || key.id > 2) return eventNotHandledErr;
    ps_process p = frontProcess();
    if (p.pid) goMacHot(s->handle, key.id, p.pid, p.launch);
    return noErr;
}

@interface PasteSlotMenuTarget : NSObject {
    ps_state *state;
}
- (id)initWithState:(ps_state *)s;
- (void)selected:(NSMenuItem *)item;
@end

@implementation PasteSlotMenuTarget
- (id)initWithState:(ps_state *)s {
    self = [super init];
    if (self) state = s;
    return self;
}
- (void)selected:(NSMenuItem *)item {
    if (state) goMacTray(state->handle, [[item representedObject] unsignedIntValue]);
}
@end

ps_state *ps_create(uintptr_t handle) {
    ps_state *s = calloc(1, sizeof(*s));
    if (s) s->handle = handle;
    return s;
}

int ps_register(ps_state *s, uint32_t id, uint32_t key, uint32_t mods) {
    if (!s || id < 1 || id > 2) return 2;
    __block int result = 2;
    onMain(^{
        static UInt32 nextSignature = 0x50530000;
        if (!s->handler) {
            EventTypeSpec spec = {kEventClassKeyboard, kEventHotKeyPressed};
            if (InstallApplicationEventHandler(hotkeyHandler, 1, &spec, s, &s->handler) != noErr) return;
            s->signature = ++nextSignature;
        }
        EventHotKeyRef replacement = NULL;
        EventHotKeyID keyID = {s->signature, id};
        OSStatus status = RegisterEventHotKey(key, mods, keyID, GetApplicationEventTarget(), kEventHotKeyExclusive, &replacement);
        if (status != noErr) {
            result = status == eventHotKeyExistsErr ? 1 : 2;
            if (!s->keys[1] && !s->keys[2] && RemoveEventHandler(s->handler) == noErr) {
                s->handler = NULL;
            }
            return;
        }
        if (s->keys[id] && UnregisterEventHotKey(s->keys[id]) != noErr) {
            UnregisterEventHotKey(replacement);
            return;
        }
        s->keys[id] = replacement;
        result = 0;
    });
    return result;
}

int ps_unregister(ps_state *s, uint32_t id) {
    if (!s || id < 1 || id > 2) return 2;
    __block int result = 0;
    onMain(^{
        if (s->keys[id]) {
            if (UnregisterEventHotKey(s->keys[id]) != noErr) result = 2;
            else s->keys[id] = NULL;
        }
        if (!s->keys[1] && !s->keys[2] && s->handler) {
            if (RemoveEventHandler(s->handler) != noErr) result = 2;
            else s->handler = NULL;
        }
    });
    return result;
}

int ps_start_tray(ps_state *s, uint32_t mask) {
    if (!s || !mask || (mask & ~15)) return 2;
    __block int result = 2;
    onMain(^{
        if (s->status) { result = 1; return; }
        NSStatusItem *status = [[[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength] retain];
        if (!status || ![status button]) {
            if (status) { [[NSStatusBar systemStatusBar] removeStatusItem:status]; [status release]; }
            return;
        }
        [[status button] setTitle:@"PS"];
        PasteSlotMenuTarget *target = [[PasteSlotMenuTarget alloc] initWithState:s];
        NSMenu *menu = [[NSMenu alloc] initWithTitle:@"PasteSlot"];
        [menu setAutoenablesItems:NO];
        NSArray *titles = @[@"Open Settings", @"Open Paste", @"Open Save", @"Quit"];
        for (NSUInteger i = 0; i < 4; ++i) {
            uint32_t bit = 1u << i;
            if (!(mask & bit)) continue;
            NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:[titles objectAtIndex:i]
                action:@selector(selected:) keyEquivalent:@""];
            [item setTarget:target];
            [item setRepresentedObject:@(bit)];
            [item setEnabled:YES];
            [menu addItem:item];
            [item release];
        }
        [status setMenu:menu];
        [menu release];
        s->status = status;
        s->menuTarget = target;
        result = 0;
    });
    return result;
}

int ps_stop_tray(ps_state *s) {
    if (!s) return 2;
    onMain(^{
        if (s->status) {
            [[NSStatusBar systemStatusBar] removeStatusItem:s->status];
            [s->status release]; s->status = nil;
        }
        if (s->menuTarget) { [s->menuTarget release]; s->menuTarget = nil; }
    });
    return 0;
}

void ps_destroy(ps_state *s) {
    if (!s) return;
    ps_stop_tray(s);
    ps_unregister(s, 1);
    ps_unregister(s, 2);
    __block BOOL removable = YES;
    onMain(^{
        // Ensure callbacks cannot reference the Go handle after destruction.
        s->handle = 0;
        if (s->handler && RemoveEventHandler(s->handler) != noErr) removable = NO;
    });
    // A handler still referencing the state must never access freed memory.
    if (removable) free(s);
}

void ps_permissions(int request, int *trusted, int *posting) {
    if (!trusted || !posting) return;
    onMain(^{
        if (request) {
            NSDictionary *options = @{(__bridge NSString *)kAXTrustedCheckOptionPrompt: @YES};
            AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)options);
        }
        *trusted = AXIsProcessTrusted() ? 1 : 0;
        *posting = 0;
        if (@available(macOS 10.15, *)) {
            if (request) CGRequestPostEventAccess();
            *posting = CGPreflightPostEventAccess() ? 1 : 0;
        }
    });
}

int ps_front(ps_process *p) {
    if (!p) return 0;
    onMain(^{ *p = frontProcess(); });
    return p->pid > 0;
}

int ps_activate(ps_process p) {
    __block int result = 0;
    onMain(^{
        NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:p.pid];
        if (!app || [app isTerminated] || ![app launchDate] ||
            [[app launchDate] timeIntervalSinceReferenceDate] != p.launch) return;
        result = [app activateWithOptions:0] ? 1 : 0;
    });
    return result;
}

int ps_read_board(ps_snapshot *snap) {
    if (!snap) return 0;
    snap->bytes = NULL; snap->length = 0; snap->present = 0; snap->count = -1;
    __block int result = 0;
    onMain(^{
        NSPasteboard *board = [NSPasteboard generalPasteboard];
        NSInteger count = [board changeCount];
        NSArray<NSPasteboardItem *> *items = [board pasteboardItems];
        if (!items || count < 0) return;
        NSString *text = nil;
        if ([items count] == 0) {
            if ([[board types] count] != 0) return;
        } else if ([items count] == 1) {
            NSPasteboardItem *item = [items objectAtIndex:0];
            NSArray *types = [item types];
            if ([types count] != 1 || ![[types objectAtIndex:0] isEqualToString:NSPasteboardTypeString]) return;
            text = [item stringForType:NSPasteboardTypeString];
            if (!text) return;
        } else return;
        NSData *data = text ? [text dataUsingEncoding:NSUTF8StringEncoding allowLossyConversion:NO] : nil;
        if (text && !data) return;
        if ([data length] > INT_MAX) return;
        char *bytes = NULL;
        if ([data length]) {
            bytes = malloc([data length]);
            if (!bytes) return;
            [data getBytes:bytes length:[data length]];
        }
        if ([board changeCount] != count) { free(bytes); return; }
        snap->bytes = bytes; snap->length = [data length]; snap->present = text ? 1 : 0;
        snap->count = count; result = 1;
    });
    return result;
}

// The count check and replacement are not atomic. Never adopt a later
// change count as our own, even if another process wrote concurrently.
int ps_write_board(int64_t expected, const char *bytes, size_t length, int present, int64_t *written) {
    if (!written) return 2;
    *written = -1;
    __block int result = 2;
    onMain(^{
        NSPasteboard *board = [NSPasteboard generalPasteboard];
        NSString *text = nil;
        if (present) {
            text = length ? [[[NSString alloc] initWithBytes:bytes length:length encoding:NSUTF8StringEncoding] autorelease] : @"";
            if (!text) return;
        }
        if ([board changeCount] != expected || expected < 0) { result = 1; return; }
        NSInteger count;
        BOOL ok;
        if (present) {
            count = [board declareTypes:@[NSPasteboardTypeString] owner:nil];
            *written = count;
            if (count < 0 || [board changeCount] != count) return;
            ok = [board setString:text forType:NSPasteboardTypeString];
        } else {
            count = [board clearContents];
            *written = count;
            ok = YES;
        }
        if (ok && count >= 0 && [board changeCount] == count) result = 0;
    });
    return result;
}

// Translate with Command held, including layouts that switch to QWERTY only
// for Command shortcuts. The input source owns the layout data until release.
static int commandCharacters(uint16_t *characters) {
    TISInputSourceRef source = TISCopyCurrentKeyboardLayoutInputSource();
    if (!source) return 0;
    CFDataRef data = (CFDataRef)TISGetInputSourceProperty(source, kTISPropertyUnicodeKeyLayoutData);
    if (!data || CFDataGetLength(data) < (CFIndex)sizeof(UCKeyboardLayout)) {
        CFRelease(source);
        return 0;
    }
    const UCKeyboardLayout *layout = (const UCKeyboardLayout *)CFDataGetBytePtr(data);
    for (UInt16 key = 0; key < 128; ++key) {
        UInt32 dead = 0;
        UniChar chars[4] = {0};
        UniCharCount length = 0;
        OSStatus status = UCKeyTranslate(layout, key, kUCKeyActionDown, cmdKey >> 8,
            LMGetKbdType(), kUCKeyTranslateNoDeadKeysMask, &dead, 4, &length, chars);
        characters[key] = status == noErr && length == 1 && dead == 0 ? chars[0] : 0;
    }
    CFRelease(source);
    return 1;
}

int ps_command_characters(uint16_t *characters) {
    if (!characters) return 0;
    __block int result = 0;
    onMain(^{ result = commandCharacters(characters); });
    return result;
}

int ps_post_paste(ps_process p, int64_t count, uint16_t key) {
    __block int result = 0;
    onMain(^{
        ps_process front = frontProcess();
        if (front.pid != p.pid || front.launch != p.launch ||
            [[NSPasteboard generalPasteboard] changeCount] != count) return;
        // Recheck the layout immediately before posting in case it changed
        // while the target was activated or the pasteboard was written.
        uint16_t characters[128];
        if (key >= 128 || !commandCharacters(characters) ||
            (characters[key] != 'v' && characters[key] != 'V')) return;
        CGEventFlags modifiers = CGEventSourceFlagsState(kCGEventSourceStateCombinedSessionState);
        if (modifiers & (kCGEventFlagMaskCommand | kCGEventFlagMaskControl |
                         kCGEventFlagMaskAlternate | kCGEventFlagMaskShift)) return;
        if (@available(macOS 10.15, *)) {
            if (!CGPreflightPostEventAccess()) return;
        } else return;
        CGEventRef down = CGEventCreateKeyboardEvent(NULL, key, true);
        CGEventRef up = CGEventCreateKeyboardEvent(NULL, key, false);
        if (down && up) {
            CGEventSetFlags(down, kCGEventFlagMaskCommand);
            CGEventSetFlags(up, kCGEventFlagMaskCommand);
            CGEventPost(kCGHIDEventTap, down);
            CGEventPost(kCGHIDEventTap, up);
            result = 1;
        }
        if (down) CFRelease(down);
        if (up) CFRelease(up);
    });
    return result;
}

#import <ServiceManagement/ServiceManagement.h>

static BOOL ps_login_bundle_valid(void) {
    NSBundle *bundle = [NSBundle mainBundle];
    return [[bundle bundleIdentifier] isEqualToString:@"io.github.tarccar.pasteslot"] &&
        [[[[bundle bundleURL] path] pathExtension] isEqualToString:@"app"] &&
        [[[bundle executableURL] lastPathComponent] isEqualToString:@"pasteslot"];
}

int ps_login_status(void) {
    __block int result = 3;
    onMain(^{
        if (@available(macOS 13.0, *)) {
            if (!ps_login_bundle_valid()) return;
            switch ([SMAppService mainAppService].status) {
                case SMAppServiceStatusNotRegistered: result = 0; break;
                case SMAppServiceStatusEnabled: result = 1; break;
                case SMAppServiceStatusRequiresApproval: result = 2; break;
                default: result = 3; break;
            }
        }
    });
    return result;
}
int ps_login_set(int enabled) {
    __block BOOL success = NO;
    onMain(^{
        if (@available(macOS 13.0, *)) {
            if (!ps_login_bundle_valid()) return;
            NSError *error = nil;
            SMAppService *service = [SMAppService mainAppService];
            success = enabled ? [service registerAndReturnError:&error] : [service unregisterAndReturnError:&error];
        }
    });
    return success ? 1 : 0;
}
