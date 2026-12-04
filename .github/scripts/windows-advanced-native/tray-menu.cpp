#include <windows.h>
#include <shellapi.h>
#include <uiautomation.h>
#include <wrl/client.h>
#include <cstdlib>
#include <cwchar>
#include <iostream>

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

static ComPtr<IUIAutomationElement> FromOwnedRectangle(IUIAutomation* automation, const RECT& rect, DWORD shellPid) {
    POINT center{rect.left + (rect.right - rect.left) / 2, rect.top + (rect.bottom - rect.top) / 2};
    ComPtr<IUIAutomationElement> current;
    ComPtr<IUIAutomationTreeWalker> walker;
    if (FAILED(automation->ElementFromPoint(center, &current)) ||
        FAILED(automation->get_RawViewWalker(&walker))) return nullptr;
    for (int depth = 0; depth < 5 && current; ++depth) {
        int process = 0;
        CONTROLTYPEID type = 0;
        BOOL hidden = TRUE;
        BSTR id = nullptr, name = nullptr;
        RECT area{};
        current->get_CurrentProcessId(&process);
        current->get_CurrentControlType(&type);
        current->get_CurrentIsOffscreen(&hidden);
        current->get_CurrentBoundingRectangle(&area);
        current->get_CurrentAutomationId(&id);
        current->get_CurrentName(&name);
        const bool knownId = id && (wcscmp(id, L"NotifyItemIcon") == 0 || wcscmp(id, L"SystemTrayIcon") == 0);
        const bool knownName = name && wcscmp(name, L"Sidravia") == 0;
        SysFreeString(id);
        SysFreeString(name);
        const bool sameOwner = static_cast<DWORD>(process) == shellPid;
        const LONG horizontal = (rect.right - rect.left) / 2 + 8;
        const LONG vertical = (rect.bottom - rect.top) / 2 + 8;
        const bool sameGeometry = !IsRectEmpty(&area) && PtInRect(&area, center) &&
            std::abs(area.left - rect.left) <= horizontal && std::abs(area.right - rect.right) <= horizontal &&
            std::abs(area.top - rect.top) <= vertical && std::abs(area.bottom - rect.bottom) <= vertical;
        std::cout << "shell_icon_point_node depth=" << depth << " type=" << type << " sameOwner=" << sameOwner
                  << " sameGeometry=" << sameGeometry << " knownId=" << knownId << " knownName=" << knownName << std::endl;
        if (sameOwner && !hidden && sameGeometry && (knownId || knownName || type == UIA_ButtonControlTypeId))
            return current;
        ComPtr<IUIAutomationElement> parent;
        if (FAILED(walker->GetParentElement(current.Get(), &parent))) return nullptr;
        current = parent;
    }
    return nullptr;
}

static int Act(HWND window, DWORD guiPid, DWORD shellPid, const wchar_t* mode) {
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
        if (status == S_OK) icon = FromOwnedRectangle(automation.Get(), rect, shellPid);
        else icon = FindIcon(automation.Get(), shellPid);
        if (!icon) Sleep(100);
    }
    if (!icon) return Report("owned_explorer_icon_not_visible_or_not_unique", E_FAIL);
    std::cout << "own_explorer_uia_icon_verified" << std::endl;
    if (wcscmp(mode, L"restore") == 0) {
        ComPtr<IUIAutomationInvokePattern> invoke;
        hr = icon->GetCurrentPatternAs(UIA_InvokePatternId, IID_PPV_ARGS(&invoke));
        if (FAILED(hr) || !invoke) return Report("explorer_icon_default_action_unavailable", hr);
        hr = invoke->Invoke();
        if (FAILED(hr)) return Report("explorer_icon_default_action_rejected", hr);
        std::cout << "explorer_icon_default_action_invoked" << std::endl;
        return 0;
    }
    if (wcscmp(mode, L"isolated-right-click") == 0) {
        // The runner and foreground desktop are disposed with this job. Recheck
        // the owned icon under the pointer immediately before ordinary input.
        if (status != S_OK) return Report("owned_icon_has_no_visible_point", E_FAIL);
        POINT center{rect.left + (rect.right - rect.left) / 2, rect.top + (rect.bottom - rect.top) / 2};
        DWORD hitOwner = 0;
        if (!GetWindowThreadProcessId(WindowFromPoint(center), &hitOwner) || hitOwner != shellPid ||
            !SetCursorPos(center.x, center.y)) return Report("owned_shell_hit_target_changed", E_ACCESSDENIED);
        POINT actual{};
        if (!GetCursorPos(&actual) || actual.x != center.x || actual.y != center.y ||
            !GetWindowThreadProcessId(WindowFromPoint(actual), &hitOwner) || hitOwner != shellPid ||
            !FromOwnedRectangle(automation.Get(), rect, shellPid))
            return Report("owned_shell_point_not_stable", E_ACCESSDENIED);
        INPUT input[2]{};
        input[0].type = input[1].type = INPUT_MOUSE;
        input[0].mi.dwFlags = MOUSEEVENTF_RIGHTDOWN;
        input[1].mi.dwFlags = MOUSEEVENTF_RIGHTUP;
        if (SendInput(2, input, sizeof(INPUT)) != 2)
            return Report("isolated_pointer_input_rejected", HRESULT_FROM_WIN32(GetLastError()));
        std::cout << "one_native_right_click_on_owned_hosted_tray_icon" << std::endl;
        return 0;
    }
    if (wcscmp(mode, L"context") != 0) return Report("invalid_tray_operation", E_INVALIDARG);
    ComPtr<IUIAutomationElement3> contextual;
    hr = icon.As(&contextual);
    if (FAILED(hr)) return Report("show_context_menu_interface_unavailable", hr);
    hr = contextual->ShowContextMenu();
    if (FAILED(hr)) return Report("explorer_show_context_menu_rejected", hr);
    std::cout << "explorer_show_context_menu_accepted" << std::endl;
    return 0;
}

int wmain(int argc, wchar_t** argv) {
    if (argc != 5) return 2;
    HRESULT hr = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
    if (FAILED(hr)) return Report("init_cannot_start_uia", hr);
    int result = Act(reinterpret_cast<HWND>(_wcstoui64(argv[1], nullptr, 10)),
                      wcstoul(argv[2], nullptr, 10), wcstoul(argv[3], nullptr, 10), argv[4]);
    CoUninitialize();
    return result;
}
