"""Read current Windows UAC context. No elevation or linked-token acquisition."""
import ctypes as c
from ctypes import wintypes as w
import json
import os
import sys

from windows_identity import identity


def active_session(session):
    if session == 0:
        return False
    wts = c.WinDLL('wtsapi32', use_last_error=True)
    query = wts.WTSQuerySessionInformationW
    query.argtypes = [w.HANDLE, w.DWORD, c.c_int, c.POINTER(c.c_void_p), c.POINTER(w.DWORD)]
    wts.WTSFreeMemory.argtypes = [c.c_void_p]
    wts.WTSFreeMemory.restype = None
    data = c.c_void_p()
    size = w.DWORD()
    if not query(None, session, 8, c.byref(data), c.byref(size)):  # WTSConnectState
        raise c.WinError(c.get_last_error())
    try:
        if not data.value or size.value != c.sizeof(c.c_int):
            raise ValueError('Invalid WTS session state')
        return c.c_int.from_address(data.value).value == 0  # WTSActive
    finally:
        wts.WTSFreeMemory(data)


def classify(current, enable_lua, active):
    token = {1: 'default', 2: 'full', 3: 'limited'}.get(current['elevation_type'])
    if token is None or enable_lua not in (0, 1):
        raise ValueError('Invalid token elevation type or EnableLUA')
    system = current['sid'] == 'S-1-5-18'
    if system:
        status = 'system'
    elif not enable_lua:
        status = 'uac_disabled'
    elif not current['session'] or not active:
        status = 'inactive_session'
    elif token == 'default':
        status = 'unsplit_token'
    elif current['admin_group'] != ('deny_only' if token == 'limited' else 'enabled'):
        status = 'unexpected_admin_group'
    elif token == 'limited' and current['integrity'] == 8192:
        status = 'filtered_admin'
    elif token == 'full' and current['integrity'] == 12288:
        status = 'elevated_admin'
    else:
        status = 'unexpected_integrity'
    return dict(status=status, enable_lua=enable_lua, token=token, system=system,
                admin_group=current['admin_group'], session=current['session'], active=active, integrity=current['integrity'])


def main():
    if os.name != 'nt':
        sys.exit('Windows only')
    import winreg
    key = r'SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System'
    with winreg.OpenKey(winreg.HKEY_LOCAL_MACHINE, key, 0, winreg.KEY_QUERY_VALUE | winreg.KEY_WOW64_64KEY) as policy:
        value, kind = winreg.QueryValueEx(policy, 'EnableLUA')
    if kind != winreg.REG_DWORD:
        raise ValueError('EnableLUA must be a DWORD')
    current = identity(uac=True)
    result = classify(current, value, active_session(current['session']))
    print(json.dumps(result))
    return 0 if result['status'] == 'filtered_admin' else 1


if __name__ == '__main__':
    sys.exit(main())
