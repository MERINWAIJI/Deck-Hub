//! The program that does the work, deck-core: requests go to it and answers
//! and events come from it in lines of JSON.
use serde_json::{Value, json};
use std::{
    collections::HashMap,
    io::{BufRead, BufReader, Write},
    os::windows::process::CommandExt,
    process::{Child, ChildStdin, Command, Stdio},
    sync::{Arc, Mutex},
    thread,
    time::{Duration, Instant},
};
use tauri::async_runtime::{Sender, channel};

const GONE: &str = "后台组件停止了，请退出后重新打开";

type Waiting = Arc<Mutex<Option<HashMap<u64, Sender<Value>>>>>; // None once it is gone

pub struct Backend {
    child: Mutex<Child>,
    input: Mutex<(u64, Option<ChildStdin>)>,
    waiting: Waiting,
}

impl Backend {
    pub fn start(demo: bool, event: impl Fn(Value) + Send + 'static) -> std::io::Result<Backend> {
        let host = std::env::current_exe()?;
        let mut cmd = Command::new(host.with_file_name("deck-core.exe"));
        cmd.arg("-host").arg(&host).arg("-pid").arg(std::process::id().to_string());
        if demo {
            cmd.arg("-demo");
        }
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        let mut child = cmd.stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::null()).creation_flags(CREATE_NO_WINDOW).spawn()?;
        let input = child.stdin.take();
        let output = BufReader::new(child.stdout.take().unwrap());
        let waiting: Waiting = Arc::new(Mutex::new(Some(HashMap::new())));
        let answers = waiting.clone();
        thread::spawn(move || {
            for line in output.lines().map_while(Result::ok) {
                let Ok(v) = serde_json::from_str::<Value>(&line) else { continue };
                if v["event"].is_string() {
                    event(v);
                    continue;
                }
                let id = v["id"].as_u64().unwrap_or(0);
                let to = answers.lock().unwrap().as_mut().and_then(|w| w.remove(&id));
                if let Some(to) = to {
                    let _ = to.blocking_send(v);
                }
            }
            answers.lock().unwrap().take(); // whoever waits learns that it is gone
            event(json!({"event": "gone"}));
        });
        Ok(Backend { child: Mutex::new(child), input: Mutex::new((0, input)), waiting })
    }

    fn send(&self, method: &str, params: Value, to: Option<Sender<Value>>) -> Result<(), String> {
        let mut input = self.input.lock().unwrap();
        input.0 += 1;
        let id = input.0;
        if let Some(to) = to {
            self.waiting.lock().unwrap().as_mut().ok_or(GONE)?.insert(id, to);
        }
        let line = json!({"id": id, "method": method, "params": params}).to_string() + "\n";
        input.1.as_mut().ok_or(GONE)?.write_all(line.as_bytes()).map_err(|_| GONE.to_string())
    }

    pub fn tell(&self, method: &str, params: Value) {
        let _ = self.send(method, params, None);
    }

    pub async fn ask(&self, method: &str, params: Value) -> Result<Value, String> {
        let (to, mut from) = channel(1);
        self.send(method, params, Some(to))?;
        let mut v = from.recv().await.ok_or(GONE)?;
        match v["error"].as_str() {
            Some(e) => Err(e.to_string()),
            None => Ok(v["result"].take()),
        }
    }

    /// Ends the program once the keyboard goes on by itself.
    pub fn leave(&self) {
        self.tell("leave", Value::Null);
        self.input.lock().unwrap().1.take();
        let mut child = self.child.lock().unwrap();
        let end = Instant::now() + Duration::from_secs(7);
        while matches!(child.try_wait(), Ok(None)) {
            if Instant::now() > end {
                let _ = child.kill();
                return;
            }
            thread::sleep(Duration::from_millis(30));
        }
    }
}
