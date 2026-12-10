#!/usr/bin/env python3
"""Run the minified Android shell against a disposable Firelink and AVD."""

import json
import os
from pathlib import Path
import platform
import re
import shlex
import shutil
import signal
import socket
import subprocess
import tempfile
import time
from urllib.parse import quote
from xml.etree import ElementTree


ROOT = Path(__file__).resolve().parents[3]
ANDROID = ROOT / "apps/android"
PHONE = "432x896"
FOLD = "816x896"
LIGHT = (241, 240, 236)
DARK = (13, 13, 12)
STAGES = (
    "Signed release APK (R8)", "Temporary API 37 emulator", "Loopback Firelink",
    "Light cold start (ready, splash, frames)", "Dark cold start (ready, splash, frames)",
    "Pair link and live hub home", "Back closes sheet, then backgrounds",
    "Session deep link", "Simulated notification tap", "Fold and unfold preserve Activity and sheet",
)


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def run(*args, timeout=20, **kwargs):
    result = subprocess.run(args, capture_output=True, timeout=timeout, **kwargs)
    if result.returncode != 0:
        output = (result.stdout + result.stderr).decode(errors="replace")
        raise RuntimeError(f"{Path(args[0]).name} exited {result.returncode}\n{output[-4000:]}")
    return result.stdout


def wait_for(description, check, timeout=20, interval=0.3):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        value = check()
        if value:
            return value
        time.sleep(interval)
    raise RuntimeError(f"Timed out waiting for {description}")


def stop(process):
    if process.poll() is None:
        process.terminate()
    try:
        process.wait(timeout=8)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait()


class Smoke:
    def __init__(self, temp):
        self.temp = temp
        self.avd = temp.name
        self.emulator = None
        self.hub = None
        self.serial = None
        self.component = None
        self.last_ui = []
        self.last_launch = ""
        self.last_focus = ""
        self.results = []
        self.env = os.environ.copy()
        self.env.update(ANDROID_AVD_HOME=str(temp / "android/avd"),
                        ANDROID_USER_HOME=str(temp / "android"),
                        ANDROID_EMULATOR_HOME=str(temp / "android"))

    def stage(self, check):
        name = STAGES[len(self.results)]
        print(f"Running {name}", flush=True)
        started = time.monotonic()
        try:
            details = check()
        except Exception as error:
            self.results.append(("FAIL", f"{time.monotonic() - started:.1f}s"))
            raise RuntimeError(f"{name}: {error}") from error
        elapsed = f"{time.monotonic() - started:.1f}s"
        self.results.append(("PASS", f"{elapsed}  {details or ''}".rstrip()))

    def build(self):
        configured_sdk = os.environ.get("ANDROID_HOME") or os.environ.get("ANDROID_SDK_ROOT")
        default_sdk = "~/Library/Android/sdk" if platform.system() == "Darwin" else "~/Android/Sdk"
        self.sdk = Path(configured_sdk or default_sdk).expanduser().resolve()
        self.adb_path = self.sdk / "platform-tools/adb"
        self.emulator_path = self.sdk / "emulator/emulator"
        self.avdmanager = self.sdk / "cmdline-tools/latest/bin/avdmanager"
        self.env.update(ANDROID_HOME=str(self.sdk), ANDROID_SDK_ROOT=str(self.sdk))
        abi = "arm64-v8a" if platform.machine() in ("arm64", "aarch64") else "x86_64"
        self.image = os.environ.get("ANDROID_SMOKE_IMAGE", f"system-images;android-37.0;google_apis_playstore;{abi}")
        image_path = self.sdk.joinpath(*self.image.split(";"))
        require((image_path / "source.properties").is_file(), f"Install SDK image {self.image}")
        for path in (self.adb_path, self.emulator_path, self.avdmanager):
            require(path.is_file(), f"Missing Android SDK tool {path}")
        for command in ("go", "ffmpeg"):
            require(shutil.which(command), f"Missing {command}")
        args = ["-Pbonfire.androidSmoke=true"]
        if web := os.environ.get("ANDROID_SMOKE_WEB_DIST"):
            args.append(f"-Pbonfire.webDist={Path(web).resolve()}")
        log = self.temp / "gradle.log"
        with log.open("wb") as output:
            result = subprocess.run(
                [ANDROID / "gradlew", ":app:minifyReleaseWithR8", ":app:assembleRelease", *args],
                cwd=ANDROID, env=self.env, stdout=output, stderr=subprocess.STDOUT,
            )
        require(result.returncode == 0, log.read_text(errors="replace")[-5000:])
        build = ANDROID / "app/build/outputs"
        apk_dir = build / "apk/release"
        metadata = json.loads((apk_dir / "output-metadata.json").read_text())
        apk, = metadata["elements"]
        self.apk = apk_dir / apk["outputFile"]
        self.package = metadata["applicationId"]
        self.component = f"{self.package}/app.bonfire.MainActivity"
        require((build / "mapping/release/mapping.txt").stat().st_size > 0, "Missing R8 mapping")
        signers = sorted(self.sdk.glob("build-tools/*/apksigner"), reverse=True)
        require(signers, "Missing Android SDK build-tools with apksigner")
        run(signers[0], "verify", self.apk, env=self.env)
        return "R8 mapping and APK signature verified"

    def adb(self, *args, timeout=15):
        require(self.serial is not None, "AVD serial not verified")
        return run(self.adb_path, "-s", self.serial, *args, env=self.env, timeout=timeout)

    def shell(self, *args, timeout=15):
        # adb joins its arguments before the device shell parses them.
        return self.adb("shell", shlex.join(args), timeout=timeout).decode(errors="replace").strip()

    def boot(self):
        run(self.avdmanager, "create", "avd", "-n", self.avd, "-k", self.image,
            env=self.env, input=b"no\n", timeout=60)
        require((Path(self.env["ANDROID_AVD_HOME"]) / f"{self.avd}.ini").is_file(),
                "avdmanager did not create the definition in the isolated AVD home")
        with socket.socket() as report, (self.temp / "emulator.log").open("wb") as log:
            report.bind(("127.0.0.1", 0))
            report.listen(1)
            report.settimeout(30)
            self.emulator = subprocess.Popen(
                [self.emulator_path, "-avd", self.avd, "-no-window", "-no-snapshot",
                 "-no-audio", "-no-boot-anim", "-no-metrics", "-gpu", "auto",
                 "-feature", "-Bluetooth,-WiFiPacketStream,-BluetoothEmulation,-UwbEmulation",
                 "-report-console", f"tcp:{report.getsockname()[1]}"],
                env=self.env, stdout=log, stderr=subprocess.STDOUT,
            )
            conn, _ = report.accept()
            with conn:
                conn.settimeout(5)
                port = int(conn.recv(16).decode())
        serial = f"emulator-{port}"

        def owns_serial():
            require(self.emulator.poll() is None, "Emulator exited during boot")
            try:
                output = run(self.adb_path, "-s", serial, "emu", "avd", "name", env=self.env, timeout=3)
            except (RuntimeError, subprocess.TimeoutExpired):
                return False
            return output.decode().splitlines()[0].strip() == self.avd

        wait_for("adb to identify the temporary AVD", owns_serial, timeout=60)
        self.serial = serial

        def booted():
            try:
                return self.shell("getprop", "sys.boot_completed", timeout=4) == "1"
            except (RuntimeError, subprocess.TimeoutExpired):
                return False

        wait_for("Android boot", booted, timeout=85, interval=1)
        api = self.shell("getprop", "ro.build.version.sdk")
        require(api == "37", f"Expected Android API 37, got {api}")
        self.shell("input", "keyevent", "82")
        self.shell("settings", "put", "system", "screen_off_timeout", "600000")
        # Isolate app surfaces from the OS launcher/activity crossfade.
        for setting in ("window_animation_scale", "transition_animation_scale"):
            self.shell("settings", "put", "global", setting, "0")
        self.shell("wm", "density", "160")
        self.shell("wm", "size", PHONE)
        self.adb("install", "-g", self.apk, timeout=35)
        # API 37's local-network permission is needed for the pinned LAN hub.
        self.shell("pm", "grant", self.package, "android.permission.ACCESS_LOCAL_NETWORK")
        return f"{self.serial}, API {api}"

    def firelink(self):
        binary = self.temp / "firelink-fixture"
        run("go", "test", "-c", "-o", binary, "./internal/hub", cwd=ROOT, timeout=90)
        # Keep the real Firelink store and TLS certificate inside this run.
        env = dict(self.env, BONFIRE_ANDROID_SMOKE="1", TMPDIR=str(self.temp), BONFIRE_HOME=str(self.temp))
        log = self.temp / "firelink.log"
        with log.open("wb") as output:
            self.hub = subprocess.Popen(
                [binary, "-test.run=^TestAndroidShellSmokeHub$", "-test.timeout=5m"],
                env=env, stdin=subprocess.PIPE, stdout=output, stderr=subprocess.STDOUT,
            )

        def fixture():
            for line in log.read_text(errors="replace").splitlines():
                if line.startswith('{"address":'):
                    return json.loads(line)
            require(self.hub.poll() is None, "Firelink fixture exited")
            return None

        self.fixture = wait_for("Firelink and both fake sessions", fixture)

    def launch(self, *args):
        self.last_launch = self.shell("am", "start", "-W", *args)
        require("Status: ok" in self.last_launch, self.last_launch)
        return self.last_launch

    def labels(self):
        outfile = "/data/local/tmp/bonfire-smoke.xml"
        self.shell("rm", "-f", outfile)
        output = self.shell("uiautomator", "dump", outfile, timeout=8)
        if "dumped to" not in output:
            return {}
        tree = ElementTree.fromstring(self.adb("exec-out", "cat", outfile))
        nodes = {}
        for node in tree.iter("node"):
            if node.get("package") == self.package:
                for label in (node.get("text"), node.get("content-desc")):
                    if label:
                        nodes[label] = node
        self.last_ui = list(nodes)
        return nodes

    def expect(self, *present, missing=(), timeout=20):
        def visible():
            nodes = self.labels()
            return nodes if all(label in nodes for label in present) and not any(
                label in nodes for label in missing
            ) else None

        return wait_for(f"UI {present}, absent {missing}", visible, timeout)

    def tap(self, label, nodes=None):
        node = (nodes if nodes is not None else self.expect(label))[label]
        left, top, right, bottom = map(int, re.findall(r"\d+", node.get("bounds", "")))
        require(right > left and bottom > top, f"{label} has no tappable bounds")
        self.shell("input", "tap", str((left + right) // 2), str((top + bottom) // 2))

    def resumed(self):
        activity = self.shell("dumpsys", "activity", "activities")
        self.last_focus = next((line.strip() for line in activity.splitlines() if "topResumedActivity=" in line), "")
        require(self.last_focus, "Missing topResumedActivity in dumpsys")
        return f"{self.package}/" in self.last_focus

    def cold_start(self, night, color):
        self.shell("input", "keyevent", "KEYCODE_HOME")
        self.shell("am", "force-stop", self.package)
        self.shell("cmd", "uimode", "night", night)
        self.shell("am", "start", "-W", "-a", "android.intent.action.MAIN", "-c", "android.intent.category.HOME")
        launcher = self.temp / f"launcher-{night}.png"
        launcher.write_bytes(self.adb("exec-out", "screencap", "-p"))
        previous, = frame_samples(launcher)

        def stable_launcher():
            nonlocal previous
            launcher.write_bytes(self.adb("exec-out", "screencap", "-p"))
            sample, = frame_samples(launcher)
            stable = close_colors(sample, previous)
            previous = sample
            return stable

        # Wait for the launcher to repaint after the system theme change.
        wait_for("stable launcher background", stable_launcher, timeout=6, interval=0.5)
        self.adb("logcat", "-b", "main", "-c")
        path = "/data/local/tmp/bonfire-start.mp4"
        # Record before launching so the transition from the launcher is present.
        with (self.temp / "record.log").open("wb") as log:
            recording = subprocess.Popen(
                [self.adb_path, "-s", self.serial, "shell", "screenrecord", "--verbose",
                 "--time-limit", "6", path],
                env=self.env, stdout=log, stderr=subprocess.STDOUT,
            )
            try:
                wait_for("screen recording", lambda: "Content area" in (self.temp / "record.log").read_text(),
                         timeout=5, interval=0.1)
                launch = self.launch("-n", self.component)
                self.expect("连接 Firelink")
                require(recording.wait(timeout=9) == 0, "screenrecord failed")
            finally:
                stop(recording)
        video = self.temp / f"startup-{night}.mp4"
        self.adb("pull", path, video)
        require("LaunchState: COLD" in launch, f"Expected cold start: {launch}")
        elapsed = re.search(r"TotalTime: (\d+)", launch)
        require(elapsed and 0 < int(elapsed[1]) < 3000, f"Splash did not end in <3000ms: {launch}")

        def fully_drawn():
            log = self.adb("logcat", "-d", "-s", "ActivityTaskManager:I").decode()
            return next((line for line in log.splitlines()
                         if f"Fully drawn {self.package}/" in line), None)

        wait_for("native fully-drawn report from the ready bridge op", fully_drawn, timeout=5)
        frames = startup_frames(video, launcher, color)
        return f"ready received; first draw {elapsed[1]} ms; {frames} tray frames"

    def pair(self):
        self.launch("-a", "android.intent.action.VIEW", "-c", "android.intent.category.BROWSABLE",
                    "-d", self.fixture["invite"], "-p", self.package)
        nodes = self.expect(self.fixture["address"], "配对")
        self.tap("配对", nodes)
        self.expect("Bonfire", "派活给一个 Keeper", timeout=30)
        self.tap("管理")
        self.expect(self.fixture["name"] + "（当前空间）")
        self.shell("input", "keyevent", "KEYCODE_BACK")
        self.expect("Bonfire", "派活给一个 Keeper")

    def back(self):
        self.tap("派活给一个 Keeper")
        self.expect("关闭派活")
        self.shell("input", "keyevent", "KEYCODE_BACK")
        self.expect("Bonfire", "派活给一个 Keeper", missing=("关闭派活",))
        require(self.resumed(), "First Back backgrounded the app")
        self.shell("input", "keyevent", "KEYCODE_BACK")
        wait_for("second Back to background the app", lambda: not self.resumed())
        self.launch("-n", self.component)
        self.expect("Bonfire", "派活给一个 Keeper")

    def route(self, source):
        hub = self.fixture["hub"]
        session = self.fixture[source + "Session"]
        uri = "bonfire://warp/" + "/".join(quote(part, safe="") for part in (hub, *session.split("/", 2)))
        args = ("-a", "android.intent.action.VIEW", "-d", uri)
        if source == "push":
            # Match Notifier.open's component, URI and String extra.
            self.launch(*args, "-n", self.component, "--es", "hub_id", hub)
        else:
            self.launch(*args, "-c", "android.intent.category.BROWSABLE", "-p", self.package)
        self.expect(self.fixture[source + "Reply"], timeout=25)

    def fold(self):
        # An open pair sheet is in-memory React state and is lost on a reload.
        draft = "https://fold.example.invalid"
        invite = self.fixture["invite"].replace(quote(self.fixture["address"], safe=""), quote(draft, safe=""))
        self.launch("-a", "android.intent.action.VIEW", "-d", invite, "-p", self.package)
        self.expect("关闭添加 Firelink", draft)

        def creations():
            log = self.adb("logcat", "-b", "events", "-d", "-s", "wm_on_create_called").decode()
            return [line for line in log.splitlines() if "app.bonfire.MainActivity" in line]

        before = creations()
        require(before, "Missing Activity creation event")
        for size in (FOLD, PHONE):
            self.shell("wm", "size", size)
            self.expect("关闭添加 Firelink", draft)
            width, height = size.split("x")
            status = self.shell("dumpsys", "window", "displays")
            require(re.search(rf"\b(?:cur|app)={width}x{height}\b", status),
                    f"Display did not reach {size}")
            require(self.resumed() and creations() == before, "MainActivity recreated or lost foreground")
        return f"{PHONE} → {FOLD} → {PHONE}"

    def diagnostics(self):
        if self.serial is not None:
            try:
                self.resumed()
            except (RuntimeError, subprocess.TimeoutExpired):
                pass
        print(f"Last launch:\n{self.last_launch or '(none)'}")
        print(f"Last foreground: {self.last_focus or '(unknown)'}")
        print(f"Last UI labels: {self.last_ui[-35:]}")
        if self.serial is not None:
            try:
                logs = self.adb("logcat", "-d", "-s",
                                "AndroidRuntime:E", "ActivityTaskManager:I", "chromium:E").decode()
                print(logs[-5000:])
            except (RuntimeError, subprocess.TimeoutExpired) as error:
                print(f"Logcat unavailable: {error}")
        for name in ("emulator.log", "firelink.log", "record.log"):
            log = self.temp / name
            if log.exists():
                lines = [line for line in log.read_text(errors="replace").splitlines()
                         if not line.startswith('{"address":')]
                print(f"Last {name}:\n" + "\n".join(lines[-12:]))

    def close(self):
        try:
            if self.hub is not None:
                self.hub.stdin.close()
                try:
                    self.hub.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    stop(self.hub)
        finally:
            if self.emulator is not None:
                stop(self.emulator)


def frame_samples(image):
    # Downsample every recorded frame. Probe left and right margins away from
    # the system bars, splash icon, pairing controls and any scroll indicator.
    width, height = 108, 224
    raw = run("ffmpeg", "-v", "error", "-i", image, "-vf", f"scale={width}:{height}:flags=area",
              "-fps_mode", "passthrough", "-pix_fmt", "rgb24", "-f", "rawvideo", "-", timeout=15)
    points = ((4, 50), (4, 150), (103, 178))
    stride = width * height * 3
    require(raw and len(raw) % stride == 0, "Empty or truncated startup video")
    offsets = [(y * width + x) * 3 for x, y in points]
    for start in range(0, len(raw), stride):
        yield tuple(tuple(raw[start + offset:start + offset + 3]) for offset in offsets)


def startup_frames(video, launcher, color):
    home, = frame_samples(launcher)
    tray = (color,) * len(home)
    frames = 0

    for index, sample in enumerate(frame_samples(video)):
        if frames == 0 and close_colors(sample, home):
            continue
        require(close_colors(sample, tray),
                f"Unexpected background in startup frame {index}: {sample}, tray={color}")
        frames += 1
    require(frames >= 5, f"Only {frames} tray frames after launcher, expected at least 5")
    return frames


def close_colors(sample, target):
    # Allow for RGB rounding after video compression and YUV conversion.
    return all(abs(a - b) <= 9 for pixel, expected in zip(sample, target)
               for a, b in zip(pixel, expected))


def interrupted(_signum, _frame):
    raise KeyboardInterrupt


def main():
    signal.signal(signal.SIGTERM, interrupted)
    temp = Path(tempfile.mkdtemp(prefix="bonfire-smoke-"))
    smoke = Smoke(temp)
    success = False
    started = None
    try:
        smoke.stage(smoke.build)
        started = time.monotonic()
        smoke.stage(smoke.boot)
        smoke.stage(smoke.firelink)
        smoke.stage(lambda: smoke.cold_start("no", LIGHT))
        smoke.stage(lambda: smoke.cold_start("yes", DARK))
        smoke.stage(smoke.pair)
        smoke.stage(smoke.back)
        smoke.stage(lambda: smoke.route("link"))
        smoke.stage(lambda: smoke.route("push"))
        smoke.stage(smoke.fold)
        require(time.monotonic() - started < 300, "Smoke took over 5 minutes after APK build")
        success = True
    except (Exception, KeyboardInterrupt) as error:
        print(f"Smoke failed: {error or 'interrupted'}", flush=True)
        smoke.diagnostics()
    finally:
        smoke.close()
        print("\nResult  Check                                                   Details")
        for index, name in enumerate(STAGES):
            status, details = smoke.results[index] if index < len(smoke.results) else ("SKIP", "")
            print(f"{status:6}  {name:55} {details}")
        if started is not None:
            print(f"Elapsed after APK build: {time.monotonic() - started:.1f}s")
        if os.environ.get("KEEP_AVD") == "1":
            print(f"AVD files retained in {temp} (ANDROID_AVD_HOME={smoke.env['ANDROID_AVD_HOME']})")
        else:
            shutil.rmtree(temp)
    return 0 if success else 1


if __name__ == "__main__":
    raise SystemExit(main())
