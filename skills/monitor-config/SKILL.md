---
name: monitor-config
description: The beacon monitor file format - checks, streams, alert rules, templates, decode modes and quiet hours. Read before editing internal/config or writing a monitor file.
---

# Monitor file

The monitor file is XML in the api-dsl language (`github.com/wow-look-at-my/api-dsl`). `beacon config example` prints a commented file. `beacon config check [file]` parses one.

```xml
<monitor version="1">
	<check name="ci" every="60s" timeout="30s" failures="3" decode="json">
		<run>gh run list --json databaseId,name,conclusion,url</run>
		<alert name="failed" key="{{ .databaseId }}" severity="badge" for="0s" repeat="4h"
		       when="{{ eq .conclusion &quot;failure&quot; }}">
			<title>CI failed: <value name="name"/></title>
			<body>optional</body>
			<open><value name="url"/></open>
		</alert>
	</check>
	<stream name="journal" decode="ndjson">
		<run>journalctl -f -o json -p err -n 0</run>
		<alert name="unit" key="{{ ._SYSTEMD_UNIT }}" severity="banner" ttl="1h">
			<title><value name="_SYSTEMD_UNIT"/> logged an error</title>
		</alert>
	</stream>
	<quiet from="23:00" to="08:00" allow="page"/>
</monitor>
```

## Sources

Source names are unique across checks and streams. The command runs under `/bin/sh -c`. A `<run>` element is api-dsl content rendered with `env`, so `<value name="env.HOME"/>` works.

## Decode modes

| Mode | For | Document |
| --- | --- | --- |
| `json` | check (default) | the decoded stdout. A non-zero exit is a failed run. |
| `lines` | check | an array of the non-blank stdout lines. A non-zero exit is a failed run. |
| `exit` | check | `{exit, stdout, stderr}`. A non-zero exit is data, not a failure. |
| `ndjson` | stream (default) | each line decoded as JSON |
| `text` | stream | each line as a string |

A whole JSON number that fits an int64 decodes as int64, so a large ID renders exactly and `gt .errors 0` compares numbers.

## Alert rules

| Attribute | Meaning |
| --- | --- |
| `name` | Rule name, the middle part of the alert ID. Default `alert`. `health` is reserved. No `/`. |
| `over` | Dotted path to the array to iterate. Unset: the document itself, or its elements when it is an array. A missing path is no items. A non-array is an error. |
| `key` | Template giving the alert key. Required with `over`, in a stream, and when the document is an array. Default: the rule name. |
| `when` | Template, or a bare path. The item fires when it renders truthy. A missing path is false. |
| `severity` | Required. |
| `for` | check only: the key must stay active this long before it fires. |
| `repeat` | pop again this often while firing and unacked. |
| `ttl` | stream only: resolve this long after the last matching line (default 1h). |

`key` and `when` can also be child elements (`<key>`, `<when>`) through api-dsl `LiftTemplates`. `<title>` is required. `<body>` and `<open>` (a URL) are optional. An empty rendered title falls back to the key. The template dot is the item.

## Progress

`<progress>` in a rule makes its alerts work that runs: a tray lists the alert apart from the others, with a bar.

```xml
<alert name="running" severity="badge" when="running">
	<title>Backup</title>
	<progress><value name="done"/>/<value name="total"/></progress>
</alert>
```

The element renders to a percent (`40%`) or a ratio (`3/10`), in whole numbers. An empty value is work with no known end.

A word in place of the number says that the work is over:

| Value | Meaning | Card |
| --- | --- | --- |
| `succeeded` | the work is over and it went well | green |
| `failed` | the work is over and it went wrong | red, strong title |
| `ended` | the work is over, no result given | grey |

The severity gives no color to work that is over. Use these values when the source still lists a job after it stops, to show the result:

```xml
<alert name="build" over="builds" key="{{ .number }}" severity="banner">
	<title><value name="name"/> #<value name="number"/> <value name="result"/></title>
	<progress>{{ if eq .result "SUCCESS" }}succeeded{{ else if eq .result "FAILURE" }}failed{{ else if .result }}ended{{ else }}{{ .percent }}%{{ end }}</progress>
</alert>
```

The card of work that is over goes dim, counts down and goes by itself. A tray lists the item apart from the work that runs, and does not count it. Work that runs again pops a new card. A value that does not parse fails the run. Each run of a check and each line of a stream moves the bar. The alert resolves like any other, and the bar goes with it.

A rule with no `<progress>` leaves the progress of its alerts alone, so `beacon progress --source <source> --rule <rule> --key <key>` can still move it.

## Commands

A command gets the PATH that `beacon install` writes into the service: the directory of the beacon binary, then the PATH of the shell. That shell ran `install`. A check finds `beacon` and the tools installed beside it by name. Run `beacon install` again after the PATH changes.

## Failures

A failed run changes no alert. After `failures` failures in a row, the source raises `<source>/health/health` at `badge`. The next good run resolves it. A stream that exits counts as a failure, then restarts after 5s, forever.

## Quiet hours

`<quiet from to allow>`: local time, `from` after `to` crosses midnight. During the window, pops of every severity outside `allow` are held. A held pop arrives when the window ends, if the alert is still firing and unacked.

## Reload

`beacon reload`, the tray's Reload item, and SIGHUP read the file again. A file that does not parse leaves the old config running. Alerts of a removed check rule resolve.
