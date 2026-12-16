//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <Carbon/Carbon.h>
#import <CoreGraphics/CoreGraphics.h>
#import <Foundation/Foundation.h>
#import <dispatch/dispatch.h>

#import "_cgo_export.h"
#import "bridge.h"

// Declare the type before writing. The returned count identifies this write
// without adopting a later owner's change count.
static BOOL writePlainText(NSPasteboard *board, NSString *text, NSInteger *count) {
    NSInteger declared = [board declareTypes:@[NSPasteboardTypeString] owner:nil];
    if (count) *count = declared;
    return [board setString:text forType:NSPasteboardTypeString];
}

// The prototype owns all AppKit state on the startup thread. No clipboard
// contents cross the bridge or appear in diagnostics.
@interface ProbeController : NSObject <NSApplicationDelegate> {
    NSStatusItem *status;
    NSMenuItem *message;
    NSMenuItem *restoreItem;
    EventHandlerRef handler;
    EventHotKeyRef pasteKey;
    EventHotKeyRef copyKey;
    NSRunningApplication *target;
    NSString *previousText;
    long long ownedCount;
    BOOL pending;
    BOOL stopping;
}
- (void)setMessage:(NSString *)text;
- (void)hotkey:(UInt32)identifier;
- (void)cleanup;
- (void)performOperation:(UInt32)identifier snapshot:(NSString *)snapshot count:(long long)count;
- (void)restoreClipboard:(id)sender;
@end

static OSStatus hotkeyCallback(EventHandlerCallRef next, EventRef event, void *data) {
    (void)next;
    EventHotKeyID key = {0};
    OSStatus result = GetEventParameter(event, kEventParamDirectObject,
        typeEventHotKeyID, NULL, sizeof(key), NULL, &key);
    if (result != noErr || key.signature != 'PSPb') return eventNotHandledErr;
    [(ProbeController *)data hotkey:key.id];
    return noErr;
}

@implementation ProbeController
- (void)setMessage:(NSString *)text {
    [message setTitle:text];
}

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    (void)notification;
    status = [[[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength] retain];
    [[status button] setTitle:@"PS Probe"];
    NSMenu *menu = [[NSMenu alloc] initWithTitle:@"PasteSlot probe"];
    [menu setAutoenablesItems:NO];
    message = [[NSMenuItem alloc] initWithTitle:@"Starting" action:NULL keyEquivalent:@""];
    [message setEnabled:NO];
    [menu addItem:message];
    [menu addItem:[NSMenuItem separatorItem]];
    NSMenuItem *permission = [[NSMenuItem alloc] initWithTitle:@"Request input permission"
        action:@selector(requestPermission:) keyEquivalent:@""];
    [permission setTarget:self];
    [menu addItem:permission];
    [permission release];
    restoreItem = [[NSMenuItem alloc] initWithTitle:@"Restore previous clipboard"
        action:@selector(restoreClipboard:) keyEquivalent:@""];
    [restoreItem setTarget:self];
    [restoreItem setEnabled:NO];
    [menu addItem:restoreItem];
    [menu addItem:[NSMenuItem separatorItem]];
    NSMenuItem *quit = [[NSMenuItem alloc] initWithTitle:@"Quit" action:@selector(quit:) keyEquivalent:@"q"];
    [quit setTarget:self];
    [menu addItem:quit];
    [quit release];
    [status setMenu:menu];
    [menu release];

    EventTypeSpec spec = {kEventClassKeyboard, kEventHotKeyPressed};
    OSStatus result = InstallApplicationEventHandler(&hotkeyCallback, 1, &spec, self, &handler);
    if (result != noErr) {
        [self setMessage:@"Hotkey handler unavailable"];
        return;
    }
    EventHotKeyID pasteID = {'PSPb', 1};
    EventHotKeyID copyID = {'PSPb', 2};
    OSStatus p = RegisterEventHotKey(kVK_ANSI_V, controlKey | shiftKey, pasteID,
        GetApplicationEventTarget(), 0, &pasteKey);
    OSStatus c = RegisterEventHotKey(kVK_ANSI_C, controlKey | shiftKey, copyID,
        GetApplicationEventTarget(), 0, &copyKey);
    if (p != noErr || c != noErr) {
        [self setMessage:@"Hotkey registration failed (conflict possible)"];
    } else {
        [self setMessage:@"Ready: Ctrl+Shift+V / Ctrl+Shift+C"];
    }
}

- (void)requestPermission:(id)sender {
    (void)sender;
    if (@available(macOS 10.15, *)) {
        BOOL allowed = CGRequestPostEventAccess();
        [self setMessage:allowed ? @"Input posting allowed" : @"Input posting not allowed"];
    } else {
        [self setMessage:@"Permission request unavailable on this version"];
    }
}

- (BOOL)canPost {
    if (@available(macOS 10.15, *)) return CGPreflightPostEventAccess();
    return NO;
}

// Snapshot only formats that can be reproduced here. The count must remain
// stable across the read. nil from pasteboardItems is treated as an error.
- (NSInteger)snapshot:(NSString **)text count:(long long *)count {
    NSPasteboard *board = [NSPasteboard generalPasteboard];
    NSInteger before = [board changeCount];
    NSArray<NSPasteboardItem *> *items = [board pasteboardItems];
    if (!items) return 0;
    NSInteger types = 0;
    BOOL plain = NO;
    NSString *value = nil;
    if ([items count] == 1) {
        NSPasteboardItem *item = [items objectAtIndex:0];
        NSArray<NSPasteboardType> *formats = [item types];
        types = [formats count];
        plain = types == 1 && [[formats objectAtIndex:0] isEqualToString:NSPasteboardTypeString];
        if (plain) value = [item stringForType:NSPasteboardTypeString];
    } else {
        types = [[board types] count];
    }
    if ([board changeCount] != before) return 0;
    int kind = goProbeSnapshot((int)[items count], (int)types, plain, value != nil);
    if (kind == 1 || kind == 2) {
        *text = value;
        *count = before;
    }
    return kind;
}

- (void)hotkey:(UInt32)identifier {
    if (stopping || pending || ownedCount >= 0) {
        [self setMessage:@"Finish or restore the previous operation first"];
        return;
    }
    if (identifier != 1 && identifier != 2) return;
    if (![self canPost]) {
        [self setMessage:@"Input permission required"];
        return;
    }
    NSRunningApplication *front = [[NSWorkspace sharedWorkspace] frontmostApplication];
    if (!front || [front processIdentifier] == [[NSRunningApplication currentApplication] processIdentifier]) {
        [self setMessage:@"No external target"];
        return;
    }
    [target release];
    target = [front retain];
    NSString *snapshotText = nil;
    long long count = -1;
    if ([self snapshot:&snapshotText count:&count] == 0) {
        [self setMessage:@"Clipboard format cannot be preserved"];
        return;
    }
    if (identifier == 2) {
        NSAlert *alert = [[NSAlert alloc] init];
        [alert setMessageText:@"Run explicit copy experiment?"];
        [alert setInformativeText:@"Copy can replace the clipboard. The source of the new data cannot be verified, so it will not be saved or restored."];
        [alert addButtonWithTitle:@"Continue"];
        [alert addButtonWithTitle:@"Cancel"];
        NSInteger response = [alert runModal];
        [alert release];
        if (response != NSAlertFirstButtonReturn) {
            [self setMessage:@"Copy cancelled"];
            return;
        }
    }
    pending = YES;
    [target activateWithOptions:0];
    // One delayed focus check lets activation and shortcut release complete.
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.4 * NSEC_PER_SEC)),
        dispatch_get_main_queue(), ^{
        if (stopping) return;
        [self performOperation:identifier snapshot:snapshotText count:count];
    });
}

- (void)performOperation:(UInt32)identifier snapshot:(NSString *)snapshot count:(long long)count {
    pending = NO;
    NSPasteboard *board = [NSPasteboard generalPasteboard];
    NSRunningApplication *front = [[NSWorkspace sharedWorkspace] frontmostApplication];
    CGEventFlags modifiers = CGEventSourceFlagsState(kCGEventSourceStateCombinedSessionState);
    CGEventFlags mask = kCGEventFlagMaskControl | kCGEventFlagMaskShift |
        kCGEventFlagMaskAlternate | kCGEventFlagMaskCommand;
    if (![self canPost] || !front || [front processIdentifier] != [target processIdentifier] ||
        (modifiers & mask) != 0 || [board changeCount] != count) {
        [self setMessage:@"Focus, permission, keys or clipboard changed; operation cancelled"];
        return;
    }

    CGKeyCode code = identifier == 1 ? kVK_ANSI_V : kVK_ANSI_C;
    CGEventRef down = CGEventCreateKeyboardEvent(NULL, code, true);
    CGEventRef up = CGEventCreateKeyboardEvent(NULL, code, false);
    if (!down || !up) {
        if (down) CFRelease(down);
        if (up) CFRelease(up);
        [self setMessage:@"Could not create input events"];
        return;
    }
    if (identifier == 1) {
        [previousText release];
        previousText = [snapshot copy];
        NSInteger written = -1;
        BOOL ok = writePlainText(board, @"PasteSlot synthetic test", &written);
        ownedCount = written;
        if (!ok) {
            [self restoreClipboard:nil];
            CFRelease(down);
            CFRelease(up);
            [self setMessage:@"Clipboard write failed; restoration attempted"];
            return;
        }
        // declareTypes returns the ownership count. Never adopt a later
        // count, since another process could have taken ownership.
        if ([board changeCount] != ownedCount) {
            [previousText release];
            previousText = nil;
            ownedCount = -1;
            CFRelease(down);
            CFRelease(up);
            [self setMessage:@"Clipboard changed before paste"];
            return;
        }
        [restoreItem setEnabled:YES];
    }
    CGEventSetFlags(down, kCGEventFlagMaskCommand);
    CGEventSetFlags(up, kCGEventFlagMaskCommand);
    CGEventPost(kCGHIDEventTap, down);
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(down);
    CFRelease(up);
    if (identifier == 1) {
        [self setMessage:@"Paste posted; inspect target, then restore clipboard"];
        return;
    }
    pending = YES;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(1 * NSEC_PER_SEC)),
        dispatch_get_main_queue(), ^{
        if (stopping) return;
        pending = NO;
        BOOL fresh = goProbeFresh(count, [board changeCount]);
        NSString *text = fresh ? [board stringForType:NSPasteboardTypeString] : nil;
        [self setMessage:(fresh && [text length] > 0)
            ? @"Copy changed clipboard; source unverified"
            : @"No fresh text observed"];
    });
}

- (void)restoreClipboard:(id)sender {
    (void)sender;
    if (ownedCount < 0) return;
    NSPasteboard *board = [NSPasteboard generalPasteboard];
    if (goProbeCanRestore(ownedCount, [board changeCount])) {
        BOOL ok = YES;
        if (previousText) {
            ok = writePlainText(board, previousText, NULL);
        } else {
            [board clearContents];
        }
        [self setMessage:ok ? @"Clipboard restored" : @"Clipboard restoration failed"];
    } else {
        [self setMessage:@"Clipboard changed; restoration skipped"];
    }
    ownedCount = -1;
    [previousText release];
    previousText = nil;
    [restoreItem setEnabled:NO];
}

- (void)quit:(id)sender {
    (void)sender;
    stopping = YES;
    [NSApp stop:nil];
    NSEvent *wake = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
        location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0
        context:nil subtype:0 data1:0 data2:0];
    [NSApp postEvent:wake atStart:NO];
}

- (void)cleanup {
    stopping = YES;
    if (ownedCount >= 0) [self restoreClipboard:nil];
    if (pasteKey) UnregisterEventHotKey(pasteKey);
    if (copyKey) UnregisterEventHotKey(copyKey);
    if (handler) RemoveEventHandler(handler);
    if (status) [[NSStatusBar systemStatusBar] removeStatusItem:status];
    [status release];
    [message release];
    [restoreItem release];
    [target release];
    [previousText release];
}

- (id)init {
    self = [super init];
    if (self) ownedCount = -1;
    return self;
}
@end

void runProbe(void) {
    @autoreleasepool {
        NSApplication *app = [NSApplication sharedApplication];
        [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
        ProbeController *controller = [[ProbeController alloc] init];
        [app setDelegate:controller];
        [app run];
        [controller cleanup];
        [app setDelegate:nil];
        [controller release];
    }
}

// Exercise the same writer on an isolated board without touching the user's
// clipboard. The named board must be released even if a write fails.
int probeTestPlainTextWrite(void) {
    @autoreleasepool {
        NSPasteboard *board = [NSPasteboard pasteboardWithUniqueName];
        if (!board) return 0;
        int result = 0;
        @try {
            NSInteger count = -1;
            NSString *sample = @"PasteSlot private probe";
            BOOL written = writePlainText(board, sample, &count);
            result = written && count >= 0 && [board changeCount] == count &&
                [[board stringForType:NSPasteboardTypeString] isEqualToString:sample];
            if (result) {
                written = writePlainText(board, @"", &count);
                result = written && [board changeCount] == count &&
                    [[board stringForType:NSPasteboardTypeString] isEqualToString:@""];
            }
        } @finally {
            [board releaseGlobally];
        }
        return result;
    }
}
