#include <windows.h>
#include <shellapi.h>
#include <sddl.h>
#include <uiautomation.h>
#include <wrl/client.h>
#include <cstdlib>
#include <cwchar>
#include <iostream>
#include <string>

using Microsoft::WRL::ComPtr;

static int Report(const char* stage, HRESULT error) {
    std::cout << stage << " hr=0x" << std::hex << static_cast<unsigned long>(error) << std::endl;
    return 1;
}

static bool IsIcon(IUIAutomationElement* node, DWORD shellPid) {
    int process = 0;
    BSTR name = nullptr, automationId = nullptr;
    BOOL hidden = TRUE;
    bool match = node && SUCCEEDED(node->get_CurrentProcessId(&process)) &&
        static_cast<DWORD>(process) == shellPid && SUCCEEDED(node->get_CurrentIsOffscreen(&hidden)) &&
        !hidden && SUCCEEDED(node->get_CurrentName(&name)) && name && wcscmp(name, L"Sidravia") == 0 &&
        SUCCEEDED(node->get_CurrentAutomationId(&automationId)) && automationId &&
        wcscmp(automationId, L"NotifyItemIcon") == 0;
    SysFreeString(automationId);
    SysFreeString(name);
    return match;
}

static ComPtr<IUIAutomationElement> FindIcon(IUIAutomation* automation, DWORD shellPid) {
    ComPtr<IUIAutomationElement> desktop, root, icon;
    ComPtr<IUIAutomationCondition> condition, nameCondition;
    ComPtr<IUIAutomationElementArray> windows;
    VARIANT process;
    VariantInit(&process);
    process.vt = VT_I4;
    process.lVal = static_cast<LONG>(shellPid);
    VARIANT name;
    VariantInit(&name);
    name.vt = VT_BSTR;
    name.bstrVal = SysAllocString(L"Sidravia");
    const HRESULT nameHr = automation->CreatePropertyCondition(UIA_NamePropertyId, name, &nameCondition);
    VariantClear(&name);
    if (FAILED(nameHr) || FAILED(automation->GetRootElement(&desktop)) ||
        FAILED(automation->CreatePropertyCondition(UIA_ProcessIdPropertyId, process, &condition)) ||
        FAILED(desktop->FindAll(TreeScope_Children, condition.Get(), &windows))) return nullptr;

    int count = 0;
    windows->get_Length(&count);
    ComPtr<IUIAutomationElement> match;
    for (int i = 0; i < count; ++i) {
        if (FAILED(windows->GetElement(i, &root))) continue;
        ComPtr<IUIAutomationElementArray> matches;
        if (FAILED(root->FindAll(TreeScope_Descendants, nameCondition.Get(), &matches))) {
            root.Reset();
            continue;
        }
        int descendants = 0;
        matches->get_Length(&descendants);
        for (int j = 0; j < descendants; ++j) {
            if (SUCCEEDED(matches->GetElement(j, &icon)) && IsIcon(icon.Get(), shellPid)) {
                if (match) return nullptr;
                match = icon;
            }
            icon.Reset();
        }
        root.Reset();
    }
    return match;
}

static int Show(HWND window, DWORD guiPid, DWORD shellPid) {
    DWORD owner = 0, shell = 0;
    HWND taskbar = FindWindowW(L"Shell_TrayWnd", nullptr);
    if (!GetWindowThreadProcessId(window, &owner) || owner != guiPid ||
        !GetWindowThreadProcessId(taskbar, &shell) || shell != shellPid) {
        return Report("window_ownership_changed", E_ACCESSDENIED);
    }

    SetProcessDPIAware();
    NOTIFYICONIDENTIFIER identifier{};
    identifier.cbSize = sizeof(identifier);
    identifier.hWnd = window;
    identifier.uID = 1;
    RECT rect{};
    HRESULT status = Shell_NotifyIconGetRect(&identifier, &rect);
    if (FAILED(status) || IsRectEmpty(&rect)) return Report("owned_shell_icon_unavailable", status);
    std::cout << "owned_shell_icon_registered hr=0x" << std::hex << status << std::endl;

    ComPtr<IUIAutomation> automation;
    HRESULT hr = CoCreateInstance(CLSID_CUIAutomation8, nullptr, CLSCTX_INPROC_SERVER,
                                  IID_PPV_ARGS(&automation));
    if (FAILED(hr)) return Report("uia_client_unavailable", hr);
    if (status == S_FALSE) {
        POINT point{rect.left + (rect.right - rect.left) / 2, rect.top + (rect.bottom - rect.top) / 2};
        ComPtr<IUIAutomationElement> overflow;
        hr = automation->ElementFromPoint(point, &overflow);
        int pid = 0;
        BSTR name = nullptr;
        bool owned = SUCCEEDED(hr) && overflow && SUCCEEDED(overflow->get_CurrentProcessId(&pid)) &&
            static_cast<DWORD>(pid) == shellPid && SUCCEEDED(overflow->get_CurrentName(&name)) && name &&
            wcscmp(name, L"Show hidden icons") == 0;
        SysFreeString(name);
        if (!owned) return Report("explorer_overflow_control_not_verified", hr);
        ComPtr<IUIAutomationInvokePattern> invoke;
        hr = overflow->GetCurrentPatternAs(UIA_InvokePatternId, IID_PPV_ARGS(&invoke));
        if (FAILED(hr) || !invoke) return Report("explorer_overflow_invoke_unavailable", hr);
        hr = invoke->Invoke();
        if (FAILED(hr)) return Report("explorer_overflow_invoke_rejected", hr);
    }

    ComPtr<IUIAutomationElement> icon;
    for (int i = 0; i < 20 && !icon; ++i) {
        icon = FindIcon(automation.Get(), shellPid);
        if (!icon) Sleep(100);
    }
    if (!icon) return Report("owned_explorer_icon_not_visible_or_not_unique", E_FAIL);
    std::cout << "own_explorer_uia_icon_verified" << std::endl;
    ComPtr<IUIAutomationElement3> contextual;
    hr = icon.As(&contextual);
    if (FAILED(hr)) return Report("show_context_menu_interface_unavailable", hr);
    hr = contextual->ShowContextMenu();
    if (FAILED(hr)) return Report("explorer_show_context_menu_rejected", hr);
    std::cout << "explorer_show_context_menu_accepted" << std::endl;
    return 0;
}

static int RunRestrictedScript(const wchar_t* script) {
    HANDLE raw = nullptr;
    if (!OpenProcessToken(GetCurrentProcess(), TOKEN_DUPLICATE | TOKEN_QUERY | TOKEN_ADJUST_DEFAULT | TOKEN_ASSIGN_PRIMARY, &raw))
        return Report("read_host_token_failed", HRESULT_FROM_WIN32(GetLastError()));
    BYTE buffer[SECURITY_MAX_SID_SIZE];
    DWORD size = sizeof(buffer);
    SID_AND_ATTRIBUTES admin{buffer, 0};
    if (!CreateWellKnownSid(WinBuiltinAdministratorsSid, nullptr, admin.Sid, &size)) {
        const auto error = GetLastError();
        CloseHandle(raw);
        return Report("administrators_sid_unavailable", HRESULT_FROM_WIN32(error));
    }
    HANDLE limited = nullptr;
    BOOL restricted = CreateRestrictedToken(raw, DISABLE_MAX_PRIVILEGE, 1, &admin, 0, nullptr, 0, nullptr, &limited);
    const auto restrictError = GetLastError();
    CloseHandle(raw);
    if (!restricted) return Report("create_restricted_token_failed", HRESULT_FROM_WIN32(restrictError));

    TOKEN_MANDATORY_LABEL label{};
    label.Label.Attributes = SE_GROUP_INTEGRITY;
    if (!ConvertStringSidToSidW(L"S-1-16-8192", &label.Label.Sid)) {
        const auto error = GetLastError();
        CloseHandle(limited);
        return Report("medium_integrity_sid_unavailable", HRESULT_FROM_WIN32(error));
    }
    BOOL lowered = SetTokenInformation(limited, TokenIntegrityLevel, &label,
                                       sizeof(label) + GetLengthSid(label.Label.Sid));
    const auto lowerError = GetLastError();
    LocalFree(label.Label.Sid);
    if (!lowered) {
        CloseHandle(limited);
        return Report("set_medium_integrity_failed", HRESULT_FROM_WIN32(lowerError));
    }

    wchar_t system[MAX_PATH];
    if (!GetSystemDirectoryW(system, MAX_PATH)) {
        const auto error = GetLastError();
        CloseHandle(limited);
        return Report("windows_powershell_path_unavailable", HRESULT_FROM_WIN32(error));
    }
    const std::wstring powershell = std::wstring(system) + L"\\WindowsPowerShell\\v1.0\\powershell.exe";
    std::wstring command = L"\"" + powershell +
        L"\" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File \"" + script + L"\"";
    wchar_t desktop[] = L"WinSta0\\Default";
    STARTUPINFOW startup{};
    startup.cb = sizeof(startup);
    startup.lpDesktop = desktop;
    PROCESS_INFORMATION child{};
    BOOL created = CreateProcessAsUserW(limited, powershell.c_str(), command.data(), nullptr, nullptr, FALSE,
                                        CREATE_NO_WINDOW, nullptr, nullptr, &startup, &child);
    const auto createError = GetLastError();
    CloseHandle(limited);
    if (!created) return Report("start_same_desktop_restricted_process_failed", HRESULT_FROM_WIN32(createError));
    CloseHandle(child.hThread);
    DWORD status = 1;
    if (WaitForSingleObject(child.hProcess, 135000) == WAIT_OBJECT_0)
        GetExitCodeProcess(child.hProcess, &status);
    else
        TerminateProcess(child.hProcess, 2);
    CloseHandle(child.hProcess);
    return static_cast<int>(status);
}

int wmain(int argc, wchar_t** argv) {
    if (argc == 3 && wcscmp(argv[1], L"--restricted-script") == 0) return RunRestrictedScript(argv[2]);
    if (argc != 4) return 2;
    HRESULT hr = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
    if (FAILED(hr)) return Report("init_cannot_start_uia", hr);
    int result = Show(reinterpret_cast<HWND>(_wcstoui64(argv[1], nullptr, 10)),
                      wcstoul(argv[2], nullptr, 10), wcstoul(argv[3], nullptr, 10));
    CoUninitialize();
    return result;
}
