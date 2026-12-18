"""Current process identity for Windows validation probes."""
import ctypes as c
from ctypes import wintypes as w
import os


class _Group(c.Structure):
    _fields_ = [('sid', c.c_void_p), ('attributes', w.DWORD)]


class _Groups(c.Structure):
    _fields_ = [('count', w.DWORD), ('entries', _Group * 1)]


def _administrator_group(security, data):
    security.IsWellKnownSid.argtypes = [c.c_void_p, c.c_int]
    count = _Groups.from_buffer(data).count
    groups = (_Group * count).from_buffer(data, _Groups.entries.offset)
    for group in groups:
        if security.IsWellKnownSid(group.sid, 26):  # WinBuiltinAdministratorsSid
            if group.attributes & 0x10:  # SE_GROUP_USE_FOR_DENY_ONLY
                return 'deny_only'
            if group.attributes & 0x04:  # SE_GROUP_ENABLED
                return 'enabled'
    return 'absent_or_disabled'


def identity(*, uac=False):
    kernel = c.WinDLL('kernel32', use_last_error=True)
    security = c.WinDLL('advapi32', use_last_error=True)
    kernel.GetCurrentProcess.restype = w.HANDLE
    kernel.IsProcessInJob.argtypes = [w.HANDLE, w.HANDLE, c.POINTER(w.BOOL)]
    kernel.IsProcessInJob.restype = w.BOOL
    kernel.ProcessIdToSessionId.argtypes = [w.DWORD, c.POINTER(w.DWORD)]
    kernel.OpenJobObjectW.argtypes = [w.DWORD, w.BOOL, w.LPCWSTR]
    kernel.OpenJobObjectW.restype = w.HANDLE
    kernel.CloseHandle.argtypes = [w.HANDLE]
    kernel.LocalFree.argtypes = [c.c_void_p]
    security.OpenProcessToken.argtypes = [w.HANDLE, w.DWORD, c.POINTER(w.HANDLE)]
    security.GetTokenInformation.argtypes = [w.HANDLE, c.c_int, c.c_void_p, w.DWORD, c.POINTER(w.DWORD)]
    security.ConvertSidToStringSidW.argtypes = [c.c_void_p, c.POINTER(c.c_void_p)]
    security.GetSidSubAuthorityCount.argtypes = [c.c_void_p]
    security.GetSidSubAuthorityCount.restype = c.POINTER(c.c_ubyte)
    security.GetSidSubAuthority.argtypes = [c.c_void_p, w.DWORD]
    security.GetSidSubAuthority.restype = c.POINTER(w.DWORD)
    token = w.HANDLE()
    inside = w.BOOL()
    session = w.DWORD()
    if not kernel.IsProcessInJob(kernel.GetCurrentProcess(), None, c.byref(inside)) or not kernel.ProcessIdToSessionId(os.getpid(), c.byref(session)) or not security.OpenProcessToken(kernel.GetCurrentProcess(), 8, c.byref(token)):
        raise c.WinError(c.get_last_error())
    try:
        def info(kind):
            size = w.DWORD()
            security.GetTokenInformation(token, kind, None, 0, c.byref(size))
            data = c.create_string_buffer(size.value)
            if not security.GetTokenInformation(token, kind, data, size, c.byref(size)):
                raise c.WinError(c.get_last_error())
            return data
        user = info(1)
        sid = c.cast(user, c.POINTER(c.c_void_p))[0]
        text = c.c_void_p()
        if not security.ConvertSidToStringSidW(sid, c.byref(text)):
            raise c.WinError(c.get_last_error())
        try:
            user_sid = c.wstring_at(text.value)
        finally:
            kernel.LocalFree(text)
        integrity = info(25)
        label = c.cast(integrity, c.POINTER(c.c_void_p))[0]
        count = security.GetSidSubAuthorityCount(label)[0]
        rid = security.GetSidSubAuthority(label, count - 1)[0]
        if uac:
            return dict(sid=user_sid, integrity=rid, session=session.value,
                        admin_group=_administrator_group(security, info(2)),
                        elevation_type=w.DWORD.from_buffer_copy(info(18)).value)
        owned = {}
        for variable in ('SIDRAVIA_NATIVE_OUTER_JOB', 'SIDRAVIA_NATIVE_WORKER_JOB'):
            if variable not in os.environ:
                continue
            job = kernel.OpenJobObjectW(4, False, os.environ[variable])
            if not job:
                raise c.WinError(c.get_last_error())
            try:
                member = w.BOOL()
                if not kernel.IsProcessInJob(kernel.GetCurrentProcess(), job, c.byref(member)):
                    raise c.WinError(c.get_last_error())
                owned[variable] = bool(member.value)
            finally:
                kernel.CloseHandle(job)
        return dict(owned_jobs=owned, pid=os.getpid(), sid=user_sid, integrity=rid, session=session.value, in_job=bool(inside.value))
    finally:
        kernel.CloseHandle(token)
