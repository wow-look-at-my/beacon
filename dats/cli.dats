# Black-box tests of the shipped beacon binary. go-toolchain stages the build
# under $GO_TOOLCHAIN_DATS_BUILD_DIR; a plain `dats test dats` from the repo
# root falls back to build/.

tests:
	# install writes this launch form into every unit and plist.
	- desc: the APE starts through /bin/sh
	  cmd: '/bin/sh "${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon" config path'
	  exit: 0
	  outputs:
		stdout:
			- "ipc "
			- "config "

	- desc: the example monitor file passes config check
	  cmd: 'B="${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon"; d=$(mktemp -d); "$B" config example > "$d/m.xml" && "$B" config check "$d/m.xml"'
	  exit: 0
	  outputs:
		stdout:
			- ": ok"
			- "check  ci"
			- "stream journal"
			- "quiet  23:00 to 08:00"

	- desc: config check names the bad element and fails
	  cmd: '"${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon" config check {inputs.bad.xml}'
	  inputs:
		files:
			bad.xml: |
				<monitor><checks/></monitor>
	  exit: 1
	  outputs:
		stderr:
			- "unknown element <checks>"

	- desc: emit with no daemon fails loudly
	  cmd: '"${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon" --server ipc:bcn-nobody-listens emit hello'
	  exit: 1
	  outputs:
		stderr:
			- "no daemon answers on ipc:bcn-nobody-listens"

	- desc: emit with no title fails
	  cmd: '"${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon" emit --key k'
	  exit: 1
	  outputs:
		stderr:
			- "a title is required"

	- desc: emit --resolve needs a key
	  cmd: '"${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon" emit --resolve'
	  exit: 1
	  outputs:
		stderr:
			- "--resolve needs --key"

	- desc: a TCP server needs a token
	  cmd: '"${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon" --server http://127.0.0.1:1 list'
	  inputs:
		env:
			BEACON_TOKEN: ""
	  exit: 1
	  outputs:
		stderr:
			- "a token is required"

	# The files differ by host: systemd and XDG on Linux, LaunchAgents on macOS.
	- desc: install --print starts beacon through a shell on every host
	  cmd: '"${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon" install --print --listen :7777'
	  exit: 0
	  outputs:
		stdout:
			- "/bin/sh"
			- "daemon"
			- ":7777"
			- "tray"
			- "PATH"

	- desc: install under Homebrew records the link, not the Cellar path, and puts its directory first on the PATH
	  cmd: 'bash {inputs.brew.sh} "${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon"'
	  inputs:
		copy:
			brew.sh: fixtures/brew.sh
	  exit: 0
	  outputs:
		stdout:
			- "PREFIX/bin/beacon"
			- "PREFIX/bin:PREFIX/tools:/usr/bin:/bin"
			- "Cellar paths through the link: 0"
			- "Cellar paths through the Cellar: 0"
			- "link paths through the Cellar: some"

	- desc: tray --replace is a flag
	  cmd: '"${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon" tray --help'
	  exit: 0
	  outputs:
		stdout:
			- "--replace"

	- desc: daemon, emit, remote ack over TCP, resolve
	  cmd: 'bash {inputs.e2e.sh} "${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon"'
	  inputs:
		copy:
			e2e.sh: fixtures/e2e.sh
	  exit: 0
	  outputs:
		stdout:
			- "emit/event/backup firing"
			- "emit/event/backup acked"
			- "emit/event/backup resolved"

	- desc: brew upgrade restarts the daemon in place, and a broken build does not replace it
	  cmd: 'bash {inputs.upgrade.sh} "${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon"'
	  inputs:
		copy:
			upgrade.sh: fixtures/upgrade.sh
	  exit: 0
	  outputs:
		stdout:
			- "broken build: beacon/upgrade/binary firing"
			- "after the broken build the daemon still runs"
			- "the same process runs: pid "
			- "watch over TCP did not drop"
			- "watch over go-ipc did not drop"
			- "daemon starts in the log: 2"
			- "emit/event/kept firing"
			- "beacon/upgrade/binary resolved"
			- "both watches saw the new alert"

	- desc: ask prints the pick, reports no answer, and a signal withdraws it
	  cmd: 'bash {inputs.ask.sh} "${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon"'
	  inputs:
		copy:
			ask.sh: fixtures/ask.sh
	  exit: 0
	  outputs:
		stdout:
			- "allow it? [Allow|Deny]"
			- "emit/event/q1 resolved Deny"
			- "q1 said: Deny status: 0"
			- "q2 said: [] status: 2"
			- "the alert resolved with no answer"
			- "bad answer status: 1"
			- '"Maybe" is not one of Allow, Deny'
			- "q3 status: 130"
			- "no alerts"

	- desc: ask with no title fails
	  cmd: '"${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon" ask --choice Yes'
	  exit: 1
	  outputs:
		stderr:
			- "a title is required"

	- desc: progress shows one item, moves it in place, and --done removes it
	  cmd: 'bash {inputs.progress.sh} "${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon"'
	  inputs:
		copy:
			progress.sh: fixtures/progress.sh
	  exit: 0
	  outputs:
		stdout:
			- "emit/event/build firing 0/40 (0%)"
			- "emit/event/build firing 12/40 (30%)"
			- "Building the app [12/40 (30%)]"
			- "emit/event/build firing 80%"
			- "linking shown: 1"
			- "emit/event/build firing ended"
			- "Building the app ABORTED [ended]"
			- "ended expires: 1"
			- "emit/event/build firing succeeded"
			- "emit/event/build resolved"
			- "no alerts"
			- "history rows: 6"
			- "no title status: 1"
			- "a new alert needs a title"

	- desc: emit --show stores the show time, and a negative one fails
	  cmd: 'bash {inputs.show.sh} "${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon"'
	  inputs:
		copy:
			show.sh: fixtures/show.sh
	  exit: 0
	  outputs:
		stdout:
			- "emit/event/saved firing"
			- "show stored: 1"
			- "negative show status: 1"
			- "--show is negative: -1s"

	- desc: progress needs a key
	  cmd: '"${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon" progress --value 10% building'
	  exit: 1
	  outputs:
		stderr:
			- "--key is required"

	- desc: progress rejects a value it cannot read
	  cmd: '"${GO_TOOLCHAIN_DATS_BUILD_DIR:-build}/beacon" progress --key k --value half building'
	  exit: 1
	  outputs:
		stderr:
			- "bad progress"
