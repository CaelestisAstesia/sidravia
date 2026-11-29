"""Read Windows Installer registrations, component clients and installed file digests."""
from ctypes import (POINTER, WinDLL, byref, c_int, create_unicode_buffer)
from ctypes.wintypes import DWORD, LPCWSTR, LPWSTR, UINT
from pathlib import Path
import hashlib
import os


CONTEXTS = {1: "managed-user", 2: "unmanaged-user", 4: "machine"}
ERROR_UNKNOWN_PRODUCT = 1605
ERROR_UNKNOWN_COMPONENT = 1607
ERROR_MORE_DATA = 234
ERROR_NO_MORE_ITEMS = 259
PRODUCT_STATES = {-1: "unknown", 1: "advertised", 2: "absent", 5: "installed"}


class Installer:
    def __init__(self, evidence):
        self.api = WinDLL("msi.dll")
        enum = [LPCWSTR, LPCWSTR, DWORD, DWORD, LPWSTR, POINTER(DWORD),
                LPWSTR, POINTER(DWORD)]
        for name in ("MsiEnumClientsExW", "MsiEnumProductsExW"):
            function = getattr(self.api, name)
            function.argtypes, function.restype = enum, UINT
        self.api.MsiGetProductInfoExW.argtypes = [LPCWSTR, LPCWSTR, DWORD, LPCWSTR, LPWSTR, POINTER(DWORD)]
        self.api.MsiGetProductInfoExW.restype = UINT
        self.api.MsiGetComponentPathExW.argtypes = [LPCWSTR, LPCWSTR, LPCWSTR, DWORD, LPWSTR, POINTER(DWORD)]
        self.api.MsiGetComponentPathExW.restype = c_int
        self.api.MsiQueryProductStateW.argtypes = [LPCWSTR]
        self.api.MsiQueryProductStateW.restype = c_int
        self.api.MsiGetFileVersionW.argtypes = [LPCWSTR, LPWSTR, POINTER(DWORD), LPWSTR, POINTER(DWORD)]
        self.api.MsiGetFileVersionW.restype = UINT
        self.binary = Path(os.environ["SystemRoot"]) / "System32/msiexec.exe"
        self.evidence = evidence

    def enumerate(self, method, selector):
        rows, guard = [], []
        for query_context in CONTEXTS:
            index = 0
            while index < 100:
                product, owner = create_unicode_buffer(39), create_unicode_buffer(512)
                context, length = DWORD(0), DWORD(len(owner))
                code = method(selector, None, query_context, index, product, byref(context), owner, byref(length))
                if code in (ERROR_NO_MORE_ITEMS, ERROR_UNKNOWN_PRODUCT, ERROR_UNKNOWN_COMPONENT):
                    guard.append({"queriedContext": CONTEXTS[query_context], "terminalCode": code})
                    break
                if code == ERROR_MORE_DATA:
                    raise RuntimeError("Windows Installer reported a SID longer than the diagnostic buffer")
                if code:
                    raise RuntimeError(f"Windows Installer enumeration failed in {CONTEXTS[query_context]}: {code}")
                rows.append({"productCode": product.value, "sid": owner.value,
                             "context": CONTEXTS.get(context.value, context.value),
                             "contextId": context.value})
                index += 1
            else:
                raise RuntimeError("unbounded component client enumeration")
        return rows, guard

    def product_value(self, product, name):
        value, length = create_unicode_buffer(1024), DWORD(1024)
        code = self.api.MsiGetProductInfoExW(product["productCode"], product["sid"] or None,
                                             product["contextId"], name, value, byref(length))
        return {"code": code, "value": value.value if code == 0 else None}

    def component_path(self, product, component):
        value, length = create_unicode_buffer(1024), DWORD(1024)
        state = self.api.MsiGetComponentPathExW(product["productCode"], component,
                                               product["sid"] or None, product["contextId"],
                                               value, byref(length))
        return {"state": state, "path": value.value}

    def file_version(self, path):
        version, language = create_unicode_buffer(64), create_unicode_buffer(256)
        vlen, llen = DWORD(len(version)), DWORD(len(language))
        code = self.api.MsiGetFileVersionW(str(path), version, byref(vlen), language, byref(llen))
        if code:
            raise RuntimeError(f"MsiGetFileVersionW failed for {path.name}: {code}")
        return {"version": version.value, "language": language.value}

    def snapshot(self, case, path):
        products = {}
        product_codes = {value["productCode"] for value in case["packages"].values()}
        clients = {}
        for filename, component in case["components"].items():
            overlaps, contexts = self.enumerate(self.api.MsiEnumClientsExW, component)
            for overlap in overlaps:
                product_codes.add(overlap["productCode"])
                overlap["pathState"] = self.component_path(overlap, component)
            clients[filename] = {"component": component, "clients": overlaps, "queries": contexts}
        for code in sorted(product_codes):
            installs, contexts = self.enumerate(self.api.MsiEnumProductsExW, code)
            for product in installs:
                product["details"] = {field: self.product_value(product, field)
                                      for field in ("State", "VersionString", "PackageCode", "InstalledProductName", "InstallLocation")}
            state = self.api.MsiQueryProductStateW(code)
            products[code] = {"instances": installs, "queries": contexts,
                              "queryState": state, "label": PRODUCT_STATES.get(state, state)}
        listing = {}
        for leaf in (*case["components"], case["unowned"]):
            path_file = path / leaf
            listing[leaf] = hashlib.sha256(path_file.read_bytes()).hexdigest() if path_file.is_file() else None
        return {"products": products, "components": clients, "files": listing}
