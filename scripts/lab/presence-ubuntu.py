#!/usr/bin/env python3
# RETIRED experiment: use native tendril-tray and scripts/lab/install-tray.sh.
# See docs/PRESENCE.md for explicit removal of legacy startup before migration.
"""Per-user Tendril tray for an Ubuntu signed-in desktop (#67 presence).

Status comes only from this machine's own surfaces: the endpoint health
page when present, otherwise the controller's dashboard port. Keys, tokens
and operator credentials are never touched. Requires the system python3
with GTK bindings and an AppIndicator:
    sudo apt install gir1.2-appindicator3-0.1 python3-gi python3-gi-cairo
Running or stopping the tray never affects the service, agent or journals.

Usage: presence-ubuntu.py [--health URL] [--page URL] [--dashboard-port N]
                          [--tendril-cli PATH] [--dashboard-state DIR]
                          [--interval SECONDS]
       presence-ubuntu.py --self-test   (no GUI needed; pure-logic checks)
"""
import argparse
import json
import socket
import subprocess
import sys
import urllib.request

DEFAULT_HEALTH = "http://127.0.0.1:9446/health"
DEFAULT_PAGE = "http://127.0.0.1:9446/"


def render_status(health_text, dashboard_port):
    """One honest status line from this machine's own surfaces only."""
    if health_text:
        try:
            h = json.loads(health_text)
        except ValueError:
            h = None
        if h is not None:
            if h.get("connected"):
                return "Tendril: connected (%s)" % (h.get("name") or h.get("device_id") or "agent")
            if h.get("last_registered"):
                return "Tendril: endpoint was registered, now unreachable to the broker"
            return "Tendril: endpoint started but never registered"
    if dashboard_port and dashboard_port > 0:
        try:
            with socket.create_connection(("127.0.0.1", dashboard_port), timeout=3):
                return "Tendril: dashboard reachable on 127.0.0.1:%d" % dashboard_port
        except OSError:
            return "Tendril: no local agent health and no dashboard on port %d" % dashboard_port
    return "Tendril: no local agent health on this machine (start the endpoint with -health, or set --dashboard-port)"


def fetch_health(url):
    try:
        with urllib.request.urlopen(url, timeout=3) as r:
            return r.read().decode("utf-8", "replace")
    except Exception:
        return None


def open_target(args):
    """Prefer the shared CLI primitive; endpoint desktops open their own page."""
    if args.dashboard_port > 0 and args.tendril_cli and args.dashboard_state:
        try:
            subprocess.run([args.tendril_cli, "dashboard-launch",
                            "-state", args.dashboard_state,
                            "-port", str(args.dashboard_port)], timeout=10)
            return
        except OSError:
            pass
    subprocess.run(["xdg-open", args.page])


def self_test():
    cases = [
        ('{"connected":true,"name":"pixel"}', 0, "Tendril: connected (pixel)"),
        ('{"connected":false,"last_registered":"2026-10-28T18:00:00Z"}', 0,
         "Tendril: endpoint was registered, now unreachable to the broker"),
        ('{"connected":false}', 0, "Tendril: endpoint started but never registered"),
        ('not json', 0, "Tendril: no local agent health on this machine (start the endpoint with -health, or set --dashboard-port)"),
        (None, 0, "Tendril: no local agent health on this machine (start the endpoint with -health, or set --dashboard-port)"),
        (None, 1, "Tendril: no local agent health and no dashboard on port 1"),
    ]
    for text, port, want in cases:
        got = render_status(text, port)
        assert got == want, (got, want)
    print("self-test ok: %d cases" % len(cases))


def main():
    ap = argparse.ArgumentParser(description="Tendril presence tray (Ubuntu desktop)")
    ap.add_argument("--health", default=DEFAULT_HEALTH)
    ap.add_argument("--page", default=DEFAULT_PAGE)
    ap.add_argument("--dashboard-port", type=int, default=0)
    ap.add_argument("--tendril-cli", default="")
    ap.add_argument("--dashboard-state", default="")
    ap.add_argument("--interval", type=int, default=20)
    ap.add_argument("--self-test", action="store_true")
    args = ap.parse_args()
    if args.self_test:
        self_test()
        return
    try:
        import gi
        gi.require_version("Gtk", "3.0")
        gi.require_version("AppIndicator3", "0.1")
        from gi.repository import AppIndicator3, GLib, Gtk
    except (ImportError, ValueError) as e:
        sys.stderr.write(
            "GTK/AppIndicator bindings unavailable (%s); install "
            "python3-gi gir1.2-appindicator3-0.1 python3-gi-cairo on an Ubuntu desktop\n" % e)
        sys.exit(1)

    indicator = AppIndicator3.Indicator.new(
        "com.thortain.tendril.tray", "utilities-system-monitor",
        AppIndicator3.IndicatorCategory.APPLICATION_STATUS)
    indicator.set_status(AppIndicator3.IndicatorStatus.ACTIVE)

    menu = Gtk.Menu()
    status_item = Gtk.MenuItem(label="Status")
    status_item.set_sensitive(False)
    refresh_item = Gtk.MenuItem(label="Refresh")
    open_item = Gtk.MenuItem(label="Open dashboard")
    quit_item = Gtk.MenuItem(label="Quit tray")

    def refresh(_):
        line = render_status(fetch_health(args.health), args.dashboard_port)
        status_item.set_label(line)  # GTK 3.10+ (Ubuntu ships 3.24)
        indicator.set_tooltip_text(line)

    def open_dash(_):
        open_target(args)

    def quit_tray(_):
        # Tray lifetime only: the service, agent and journals keep running.
        Gtk.main_quit()

    refresh_item.connect("activate", refresh)
    open_item.connect("activate", open_dash)
    quit_item.connect("activate", quit_tray)
    for item in (status_item, refresh_item, open_item, Gtk.SeparatorMenuItem(), quit_item):
        menu.append(item)
    menu.show_all()
    indicator.set_menu(menu)
    refresh(None)
    GLib.timeout_add_seconds(max(5, args.interval), lambda: (refresh(None), False)[1])
    Gtk.main()


if __name__ == "__main__":
    main()
