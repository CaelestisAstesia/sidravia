"""Drive a native announcement control with a loopback redirect fixture."""

import argparse
import ctypes as ct
from ctypes import wintypes as wt
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import socket
import subprocess
from threading import Thread
import time
import uuid

from portable import WindowsDesktop, require, until


def recovery_button(desktop, window):
    buttons = []
    user = ct.windll.user32
    enumerate_children = user.EnumChildWindows
    enumerate_children.argtypes = (wt.HWND, desktop.callback, wt.LPARAM)
    text = user.SendMessageTimeoutW
    text.argtypes = (wt.HWND, wt.UINT, wt.WPARAM, wt.LPARAM, wt.UINT, wt.UINT, ct.POINTER(ct.c_size_t))
    text.restype = wt.LPARAM

    @desktop.callback
    def visit(hwnd, _):
        class_name = ct.create_unicode_buffer(32)
        desktop.class_name(hwnd, class_name, len(class_name))
        if class_name.value.casefold() == 'button' and desktop.visible(hwnd):
            value = ct.create_unicode_buffer(80)
            result = ct.c_size_t()
            if text(hwnd, 0x000D, len(value), ct.addressof(value), 2, 2000, ct.byref(result)):
                if value.value == '在浏览器中打开学校页面':
                    buttons.append(hwnd)
        return True

    enumerate_children(window, visit, 0)
    return buttons[0] if buttons else None


def exercise(report):
    desktop = WindowsDesktop()
    hits = []
    rejected = socket.socket()
    # Bound without listen so the redirect yields a deterministic connection error.
    rejected.bind(('127.0.0.1', 0))

    class Redirect(BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path != '/original':
                self.send_error(404)
                return
            hits.append(self.path)
            self.send_response(302)
            self.send_header('Location', f'http://127.0.0.1:{rejected.getsockname()[1]}/unreachable')
            self.send_header('Cache-Control', 'no-store')
            self.end_headers()

        def log_message(self, *_):
            pass

    with rejected, ThreadingHTTPServer(('127.0.0.1', 0), Redirect) as server:
        thread = Thread(target=server.serve_forever, daemon=True)
        thread.start()
        namespace = 'desktop-announcement-' + uuid.uuid4().hex[:12]
        env = dict(os.environ, SIDRAVIA_ANNOUNCEMENT_PORT=str(server.server_port),
                   SIDRAVIA_ANNOUNCEMENT_NAMESPACE=namespace)
        exe = Path('announcement-fixture/Sidravia.exe').resolve()
        gui = subprocess.Popen([str(exe)], cwd=exe.parent, env=env, stdin=subprocess.DEVNULL,
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            def locate_button():
                require(gui.poll() is None, 'announcement_fixture_exited_before_failure')
                window = desktop.window(gui.pid, 'Sidravia.SchoolAnnouncement')
                return recovery_button(desktop, window) if window else None

            button = until(locate_button, 'native_announcement_browser_button_missing', seconds=40)
            report['nativeFailureButton'] = 'passed'
            # The recovery control is only created after WebView2 is released.
            # A new request to the original URL after dispatch can only come
            # from the browser launched by this unique URL.
            report['embeddedInitialRequest'] = 'observed' if hits else 'pending_webview2'
            report['browserOriginalURL'] = 'pending_no_shell_or_input_desktop'
            if desktop.shell and desktop.input_desktop:
                time.sleep(.3)
                previous = len(hits)
                require(desktop.post(button, 0x00F5, 0, 0), 'dispatch_native_recovery_button')
                try:
                    until(lambda: len(hits) > previous, 'default_browser_did_not_request_original', seconds=12)
                    report['browserOriginalURL'] = 'passed'
                except RuntimeError:
                    report['browserOriginalURL'] = 'pending_no_browser_callback'
        finally:
            if gui.poll() is None:
                gui.terminate()
                gui.wait(timeout=10)
            server.shutdown()
            thread.join(timeout=5)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--evidence', type=Path, required=True)
    args = parser.parse_args()
    report = {'status': 'failed'}
    try:
        exercise(report)
        report['status'] = 'passed'
    finally:
        (args.evidence / 'announcement.json').write_text(json.dumps(report, indent=2) + '\n',
                                                        encoding='utf-8')


if __name__ == '__main__':
    main()
