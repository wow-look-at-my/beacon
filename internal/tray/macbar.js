// macbar.js is the macOS menu bar item.
ObjC.import('Cocoa');

var app = $.NSApplication.sharedApplication;
app.setActivationPolicy($.NSApplicationActivationPolicyAccessory);
var statusItem = $.NSStatusBar.systemStatusBar.statusItemWithLength($.NSVariableStatusItemLength);
var input = $.NSFileHandle.fileHandleWithStandardInput;
var output = $.NSFileHandle.fileHandleWithStandardOutput;
var pending = '';
var handler;

function send(message) {
	var line = $(JSON.stringify(message) + '\n');
	output.writeData(line.dataUsingEncoding($.NSUTF8StringEncoding));
}

function buildMenu(entries) {
	var menu = $.NSMenu.alloc.init;
	menu.setAutoenablesItems(false);
	entries.forEach(function (entry) {
		if (entry.separator) {
			menu.addItem($.NSMenuItem.separatorItem);
			return;
		}
		var item = $.NSMenuItem.alloc.initWithTitleActionKeyEquivalent($(entry.title), 'clicked:', $(''));
		item.setTarget(handler);
		item.setTag(entry.id || 0);
		item.setEnabled(!entry.disabled);
		if (entry.children && entry.children.length) {
			item.setSubmenu(buildMenu(entry.children));
		}
		menu.addItem(item);
	});
	return menu;
}

function apply(message) {
	if (message.icon) {
		var image = $.NSImage.alloc.initWithContentsOfFile($(message.icon));
		if (image.isNil()) {
			throw new Error('cannot load the icon ' + message.icon);
		}
		image.setSize($.NSMakeSize(18, 18));
		statusItem.button.setImage(image);
	}
	if (message.tooltip !== undefined) {
		statusItem.button.setToolTip($(message.tooltip));
	}
	if (message.menu) {
		statusItem.setMenu(buildMenu(message.menu));
	}
	if (message.seq) {
		send({ applied: message.seq });
	}
}

ObjC.registerSubclass({
	name: 'BeaconMenuHandler',
	methods: {
		'clicked:': {
			types: ['void', ['id']],
			implementation: function (sender) {
				var id = Number(sender.tag);
				if (id) {
					send({ click: id });
				}
			},
		},
		'dataReady:': {
			types: ['void', ['id']],
			implementation: function (note) {
				var data = input.availableData;
				// No data means the parent closed the pipe: the tray is gone.
				if (Number(data.length) === 0) {
					app.terminate($());
					return;
				}
				pending += $.NSString.alloc.initWithDataEncoding(data, $.NSUTF8StringEncoding).js;
				var lines = pending.split('\n');
				pending = lines.pop();
				lines.forEach(function (line) {
					if (!line) {
						return;
					}
					try {
						apply(JSON.parse(line));
					} catch (e) {
						send({ error: String(e) });
					}
				});
				input.waitForDataInBackgroundAndNotify;
			},
		},
	},
});

handler = $.BeaconMenuHandler.alloc.init;
$.NSNotificationCenter.defaultCenter.addObserverSelectorNameObject(handler, 'dataReady:', $.NSFileHandleDataAvailableNotification, input);
input.waitForDataInBackgroundAndNotify;
send({ ready: true });
app.run;
