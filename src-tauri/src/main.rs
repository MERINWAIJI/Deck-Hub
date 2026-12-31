//! Deck Hub: fans, keyboard lights and USB drives in one window. This
//! program has the window and the icon in the notification area; deck-core
//! does the work.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod backend;
mod single;

use backend::Backend;
use serde_json::{Value, json};
use std::{sync::Mutex, thread};
use tauri::{
    AppHandle, Emitter, Manager, RunEvent, State, WebviewUrl, WebviewWindowBuilder, WindowEvent,
    menu::{Menu, MenuItem, PredefinedMenuItem},
    tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent},
};

#[tauri::command]
async fn call(window: tauri::WebviewWindow, backend: State<'_, Backend>, method: String, params: Value) -> Result<Value, String> {
    let night = params.get("on").and_then(Value::as_bool);
    let result = backend.ask(&method, params).await?;
    let theme = match method.as_str() {
        "info" => result.get("night").and_then(Value::as_bool),
        "setNight" => night,
        _ => None,
    };
    if let Some(dark) = theme {
        let _ = window.set_theme(Some(if dark { tauri::Theme::Dark } else { tauri::Theme::Light }));
    }
    Ok(result)
}

#[tauri::command]
fn quit(app: AppHandle) {
    leave(&app);
}

/// Quits the app, off the main thread: the keyboard may take a moment.
fn leave(app: &AppHandle) {
    let app = app.clone();
    thread::spawn(move || {
        if let Some(w) = app.get_webview_window("main") {
            let _ = w.hide();
        }
        app.state::<Backend>().leave();
        app.exit(0);
    });
}

static OPENING: Mutex<()> = Mutex::new(());

/// Shows the window in front. Closing it ends it, so that the app takes
/// little memory in the tray, and here it is made anew. Not on the main
/// thread, where making a window would wait for itself.
fn open(app: &AppHandle) {
    let app = app.clone();
    thread::spawn(move || {
        let _one = OPENING.lock().unwrap();
        if let Some(w) = app.get_webview_window("main") {
            let _ = w.unminimize();
            let _ = w.show();
            let _ = w.set_focus();
            return;
        }
        let mut b = WebviewWindowBuilder::new(&app, "main", WebviewUrl::default())
            .title("Deck Hub")
            .inner_size(1100.0, 760.0)
            .min_inner_size(900.0, 600.0)
            .center();
        // Copies of different rights cannot share the browser's folder.
        if let Ok(d) = app.path().app_local_data_dir() {
            b = b.data_directory(d.join(if single::is_admin() { "webview-admin" } else { "webview" }));
        }
        match b.build() {
            Ok(w) => {
                let _ = w.set_focus();
            }
            Err(e) => single::alert(&format!("打不开窗口：{e}")),
        }
    });
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    let has = |a: &str| args.iter().any(|x| x == a);
    let demo = has("--demo");
    // The folder it was started in would keep a USB drive from being ejected.
    if let Some(d) = std::env::var_os("SystemRoot") {
        let _ = std::env::set_current_dir(std::path::Path::new(&d).join("System32"));
    }
    if let Some(pid) = args.iter().position(|a| a == "--after").and_then(|i| args.get(i + 1)?.parse().ok()) {
        single::wait_exit(pid);
    }
    if has("--quit") {
        single::tell(demo, true);
        single::take(demo, 100);
        return;
    }
    let Some(only) = single::take(demo, if has("--after") { 100 } else { 0 }) else {
        if !has("--tray") {
            single::tell(demo, false);
        }
        return;
    };
    let hidden = has("--tray");
    single::let_taskbar_tell();
    let app = tauri::Builder::default()
        .invoke_handler(tauri::generate_handler![call, quit])
        .setup(move |app| {
            let h = app.handle().clone();
            let backend = Backend::start(demo, move |v| {
                let _ = h.emit("core", v);
            })
            .inspect_err(|e| single::alert(&format!("后台组件没有启动：{e}")))?;
            app.manage(backend);
            let show = MenuItem::with_id(app, "open", "打开 Deck Hub", true, None::<&str>)?;
            let quit = MenuItem::with_id(app, "quit", "退出", true, None::<&str>)?;
            TrayIconBuilder::with_id("main")
                .icon(app.default_window_icon().unwrap().clone())
                .tooltip("Deck Hub")
                .menu(&Menu::with_items(app, &[&show, &PredefinedMenuItem::separator(app)?, &quit])?)
                .show_menu_on_left_click(false)
                .on_menu_event(|app, e| if e.id() == "quit" { leave(app) } else { open(app) })
                .on_tray_icon_event(|tray, e| {
                    if let TrayIconEvent::Click { button: MouseButton::Left, button_state: MouseButtonState::Up, .. } = e {
                        open(tray.app_handle());
                    }
                })
                .build(app)?;
            let h = app.handle().clone();
            only.listen(move |quit| if quit { leave(&h) } else { open(&h) });
            if !hidden {
                open(app.handle());
            }
            Ok(())
        })
        .on_window_event(|w, e| {
            // Nobody reads the temperatures of a window out of sight.
            let away = match e {
                WindowEvent::Resized(_) => w.is_minimized().unwrap_or(false),
                WindowEvent::Destroyed => true,
                _ => return,
            };
            w.state::<Backend>().tell("away", json!({"on": away}));
        })
        .build(tauri::generate_context!());
    match app {
        // Without a window, the app stays in the tray.
        Ok(app) => app.run(|_, e| {
            if let RunEvent::ExitRequested { code: None, api, .. } = e {
                api.prevent_exit();
            }
        }),
        Err(e) => single::alert(&format!("程序没能启动：{e}")),
    }
}
