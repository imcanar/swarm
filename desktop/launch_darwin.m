#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

extern char *goLauncherMessage(char *fn, char *arg);
extern void goLauncherClosed(void);

// The page calls these like the WebView2 bindings on Windows.
static NSString *const bridge =
	@"window._cpQueue = [];"
	@"window._cpResolve = v => { const r = window._cpQueue.shift(); if (r) r(v); };"
	@"window.cpAsk = (fn, arg) => new Promise(r => { window._cpQueue.push(r);"
	@"  webkit.messageHandlers.cp.postMessage({fn: fn, arg: arg}); });"
	@"window.cpWatch = t => cpAsk('watch', t);"
	@"window.cpDownload = () => webkit.messageHandlers.cp.postMessage({fn: 'download', arg: ''});"
	@"window.cpLicenses = () => webkit.messageHandlers.cp.postMessage({fn: 'licenses', arg: ''});"
	@"window.cpSource = () => webkit.messageHandlers.cp.postMessage({fn: 'source', arg: ''});"
	@"window.cpForget = id => webkit.messageHandlers.cp.postMessage({fn: 'forget', arg: id});"
	@"window.cpSetVpn = m => webkit.messageHandlers.cp.postMessage({fn: 'setVpn', arg: m});"
	@"window.cpSetEngine = m => cpAsk('setEngine', m);"
	@"window.cpLists = q => cpAsk('lists', q);"
	@"window.cpSetting = kv => webkit.messageHandlers.cp.postMessage({fn: 'setting', arg: kv});";

@interface CPLauncher : NSObject <WKScriptMessageHandler, WKUIDelegate, WKNavigationDelegate, NSWindowDelegate>
@property(strong) NSWindow *window;
@property(strong) WKWebView *web;
@property BOOL loaded; // the launcher page went in: nothing else ever may
@end

static CPLauncher *launcher; // the one on screen

// Built without ARC: what is made with alloc or new here is released here.
@implementation CPLauncher
// text is v when the page sent a string, else "": a number or null from the
// page must not reach -UTF8String, which only strings answer.
static NSString *text(id v) { return [v isKindOfClass:[NSString class]] ? v : @""; }

// The web view shows the launcher page and nothing else: a file or link
// dropped on it, a link or a form in it, would navigate it to a page the
// bridge then serves. The first navigation is the page itself (loadHTMLString).
- (void)webView:(WKWebView *)web decidePolicyForNavigationAction:(WKNavigationAction *)action
	decisionHandler:(void (^)(WKNavigationActionPolicy))decide {
	if (!self.loaded && action.targetFrame.isMainFrame) {
		self.loaded = YES;
		decide(WKNavigationActionPolicyAllow);
		return;
	}
	decide(WKNavigationActionPolicyCancel);
}

- (void)userContentController:(WKUserContentController *)ucc didReceiveScriptMessage:(WKScriptMessage *)msg {
	if (!msg.frameInfo.isMainFrame) return; // the launcher has no frames
	if (![msg.body isKindOfClass:[NSDictionary class]]) return;
	NSDictionary *body = msg.body;
	NSString *fn = text(body[@"fn"]);
	char *reply = goLauncherMessage((char *)[fn UTF8String], (char *)[text(body[@"arg"]) UTF8String]);
	if ([fn isEqualToString:@"watch"] || [fn isEqualToString:@"setEngine"] ||
	    [fn isEqualToString:@"lists"]) {
		NSData *json = [NSJSONSerialization dataWithJSONObject:@[[NSString stringWithUTF8String:reply]] options:0 error:nil];
		NSString *arg = [[[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding] autorelease];
		[self.web evaluateJavaScript:[NSString stringWithFormat:@"window._cpResolve(%@[0])", arg] completionHandler:nil];
	}
	free(reply);
}

// A web view shows no file chooser by itself: without this, Open a file in
// Import and Restore in Settings did nothing on a Mac (WebView2 has its own).
- (void)webView:(WKWebView *)web runOpenPanelWithParameters:(WKOpenPanelParameters *)params
	initiatedByFrame:(WKFrameInfo *)frame completionHandler:(void (^)(NSArray<NSURL *> *))done {
	NSOpenPanel *panel = [NSOpenPanel openPanel];
	panel.canChooseFiles = YES;
	panel.canChooseDirectories = NO;
	panel.allowsMultipleSelection = params.allowsMultipleSelection;
	[panel beginSheetModalForWindow:self.window completionHandler:^(NSModalResponse r) {
		done(r == NSModalResponseOK ? panel.URLs : nil);
	}];
}

- (void)windowWillClose:(NSNotification *)n {
	// Out of the Dock again: while a channel plays, the player is the app's only icon.
	[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
	goLauncherClosed();
	// Not here: Cocoa is still using the window it closes.
	dispatch_async(dispatch_get_main_queue(), ^{ [self end]; });
}

// end lets the page go: kept, each return to the launcher left another web
// process of 60 MB behind. The handler holds the launcher, and it the web view.
- (void)end {
	[self.web stopLoading];
	[self.web.configuration.userContentController removeScriptMessageHandlerForName:@"cp"];
	self.web.UIDelegate = nil;
	self.web.navigationDelegate = nil;
	self.window.delegate = nil;
	self.window.contentView = nil;
	self.web = nil;
	self.window = nil;
	if (launcher == self) launcher = nil;
	[self release]; // cpShowLauncher's
}
@end

void cpShowLauncher(char *html) {
	NSString *page = [NSString stringWithUTF8String:html];
	free(html);
	dispatch_async(dispatch_get_main_queue(), ^{
		launcher = [CPLauncher new];
		WKWebViewConfiguration *cfg = [[WKWebViewConfiguration new] autorelease];
		[cfg.userContentController addScriptMessageHandler:launcher name:@"cp"];
		[cfg.userContentController addUserScript:[[[WKUserScript alloc] initWithSource:bridge
			injectionTime:WKUserScriptInjectionTimeAtDocumentStart forMainFrameOnly:YES] autorelease]];
		NSRect frame = NSMakeRect(0, 0, 1040, 680); // launcherWidth, launcherHeight in launch.go
		launcher.web = [[[WKWebView alloc] initWithFrame:frame configuration:cfg] autorelease];
		launcher.web.UIDelegate = launcher;
		launcher.web.navigationDelegate = launcher;
		launcher.window = [[[NSWindow alloc] initWithContentRect:frame
			styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable
			backing:NSBackingStoreBuffered defer:NO] autorelease];
		launcher.window.title = @"Swarm";
		launcher.window.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
		launcher.window.releasedWhenClosed = NO;
		launcher.window.backgroundColor = [NSColor colorWithRed:0x0f/255.0 green:0x11/255.0 blue:0x15/255.0 alpha:1];
		launcher.window.contentView = launcher.web;
		launcher.window.delegate = launcher;
		[launcher.web loadHTMLString:page baseURL:nil];
		[launcher.window center];
		[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
		[launcher.window makeKeyAndOrderFront:nil];
		[NSApp activateIgnoringOtherApps:YES];
	});
}

void cpCloseLauncher(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[launcher.window close];
	});
}



