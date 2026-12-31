//! One copy of the app at a time. A second one has the first show its
//! window, or quit, through named events. They let programs with normal
//! rights signal a copy that runs as administrator.
use std::{ptr::null, thread, time::Duration};
use windows_sys::Win32::{
    Foundation::*,
    Security::{Authorization::ConvertStringSecurityDescriptorToSecurityDescriptorW, SECURITY_ATTRIBUTES},
    System::Threading::*,
    UI::WindowsAndMessaging::{ASFW_ANY, AllowSetForegroundWindow},
};

pub fn wide(s: &str) -> Vec<u16> {
    s.encode_utf16().chain([0]).collect()
}

pub struct Only {
    show: isize,
    quit: isize,
}

fn name(demo: bool, what: &str) -> Vec<u16> {
    wide(&format!("Local\\DeckHub{}-{what}", if demo { "-demo" } else { "" }))
}

/// Takes the place of the only copy, waiting for up to `patience` tenths of
/// a second for another to leave it. None if that stays.
pub fn take(demo: bool, mut patience: u32) -> Option<Only> {
    unsafe {
        // The user at this computer, administrators and Windows, from
        // medium integrity up.
        let sddl = wide("D:(A;;GA;;;IU)(A;;GA;;;BA)(A;;GA;;;SY)S:(ML;;NW;;;ME)");
        let mut sa = SECURITY_ATTRIBUTES { nLength: size_of::<SECURITY_ATTRIBUTES>() as u32, lpSecurityDescriptor: std::ptr::null_mut(), bInheritHandle: 0 };
        ConvertStringSecurityDescriptorToSecurityDescriptorW(sddl.as_ptr(), 1, &mut sa.lpSecurityDescriptor, std::ptr::null_mut());
        loop {
            let m = CreateMutexW(&sa, 0, name(demo, "Only").as_ptr());
            if !m.is_null() && GetLastError() != ERROR_ALREADY_EXISTS {
                break; // held until the process ends
            }
            if !m.is_null() {
                CloseHandle(m);
            }
            if patience == 0 {
                return None;
            }
            patience -= 1;
            thread::sleep(Duration::from_millis(100));
        }
        let event = |what| CreateEventW(&sa, 0, 0, name(demo, what).as_ptr()) as isize;
        Some(Only { show: event("Show"), quit: event("Quit") })
    }
}

/// Tells the copy that runs to show its window or to quit.
pub fn tell(demo: bool, quit: bool) {
    unsafe {
        AllowSetForegroundWindow(ASFW_ANY);
        let h = OpenEventW(EVENT_MODIFY_STATE, 0, name(demo, if quit { "Quit" } else { "Show" }).as_ptr());
        if !h.is_null() {
            SetEvent(h);
            CloseHandle(h);
        }
    }
}

impl Only {
    /// Calls back when another copy asks something, on a thread of its own.
    pub fn listen(self, asked: impl Fn(bool) + Send + 'static) {
        thread::spawn(move || loop {
            let events = [self.show as HANDLE, self.quit as HANDLE];
            match unsafe { WaitForMultipleObjects(2, events.as_ptr(), 0, INFINITE) } {
                WAIT_OBJECT_0 => asked(false),
                1 => asked(true),
                _ => return,
            }
        });
    }
}

/// Waits for the process `pid` to end, for 10 seconds at most.
pub fn wait_exit(pid: u32) {
    unsafe {
        let h = OpenProcess(PROCESS_SYNCHRONIZE, 0, pid);
        if !h.is_null() {
            WaitForSingleObject(h, 10_000);
            CloseHandle(h);
        }
    }
}

/// Lets the taskbar say that it started, which it may do after the app does
/// at login: the icon has to be added then. Windows keeps such messages from
/// programs that run as administrator unless they ask for them.
pub fn let_taskbar_tell() {
    use windows_sys::Win32::UI::WindowsAndMessaging::{ChangeWindowMessageFilter, MSGFLT_ADD, RegisterWindowMessageW};
    unsafe { ChangeWindowMessageFilter(RegisterWindowMessageW(wide("TaskbarCreated").as_ptr()), MSGFLT_ADD) };
}

pub fn is_admin() -> bool {
    unsafe { windows_sys::Win32::UI::Shell::IsUserAnAdmin() != 0 }
}

/// Says something when there is no window for it.
pub fn alert(text: &str) {
    use windows_sys::Win32::UI::WindowsAndMessaging::{MB_ICONERROR, MessageBoxW};
    unsafe { MessageBoxW(null::<()>() as _, wide(text).as_ptr(), wide("Deck Hub").as_ptr(), MB_ICONERROR) };
}
