package app.bonfire.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalLifecycleOwner
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.TerminalModel
import app.bonfire.term.Grid
import bonfire.v1.SessionRef
import bonfire.v1.TerminalMode
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import app.bonfire.term.Color as TermColor

private val TermBg = Color(0xFF1E1E1E)
private val TermFg = Color(0xFFD4D4D4)
/** Font size when driving; the grid follows the screen at this size. */
private const val CONTROL_SP = 13f
private const val MIN_SP = 6f
private const val MAX_SP = 16f

/**
 * A session's terminal (docs/architecture.md §8.4): a mirror by default;
 * after "接管" the pane takes this screen's size and keys go to it.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TerminalScreen(hubs: Hubs, hub: HubState, key: String, onBack: (() -> Unit)?, split: Dp? = null) {
    val link = hubs.link(hub.account.hubId) ?: return
    val scope = rememberCoroutineScope()
    val ref = remember(key) {
        val p = key.split("/", limit = 3)
        SessionRef(machine_id = p[0], env_id = p.getOrElse(1) { "" }, session_id = p.getOrElse(2) { "" })
    }
    val model = remember(hub.account.hubId, key) { TerminalModel(link, ref, scope) }
    DisposableEffect(model) {
        model.open()
        onDispose { model.close() }
    }
    val view by model.view.collectAsStateWithLifecycle()
    var note by remember { mutableStateOf<String?>(null) }
    var want by remember { mutableStateOf<Pair<Int, Int>?>(null) } // grid size when driving
    val driving = view.mode == TerminalMode.TERMINAL_MODE_CONTROL

    // In the background for a while: give the pane back (docs/protocol.md §9.3).
    val owner = LocalLifecycleOwner.current
    DisposableEffect(owner, model) {
        var resume = false
        val obs = LifecycleEventObserver { _, e ->
            when (e) {
                Lifecycle.Event.ON_STOP -> if (model.driving) {
                    resume = true
                    model.release(afterSeconds = 25)
                }
                Lifecycle.Event.ON_START -> if (resume) {
                    resume = false
                    want?.let { (c, r) -> scope.launch { model.takeControl(c, r) } }
                }
                else -> {}
            }
        }
        owner.lifecycle.addObserver(obs)
        onDispose { owner.lifecycle.removeObserver(obs) }
    }

    val title = hub.fleet.session(key)?.displayTitle() ?: ref.session_id
    val takeOver = {
        want?.let { (c, r) -> scope.launch { note = model.takeControl(c, r) } }
        Unit
    }
    val canDrive = hub.account.role == "owner"
    val canvas: @Composable (Modifier) -> Unit = { m ->
        Column(m.background(TermBg)) {
            Banner(view.mode, view.reason, note, onForce = {
                val (c, r) = want ?: return@Banner
                scope.launch { note = model.takeControl(c, r, force = true) }
            }, onReopen = { scope.launch { model.reopen() } })
            TerminalCanvas(model.grid, view.version, driving, Modifier.weight(1f).fillMaxWidth(),
                onFit = { c, r ->
                    want = c to r
                    model.resize(c, r)
                },
                onScroll = { model.scroll(it) })
        }
    }

    if (split != null) {
        // Half folded: the terminal above the hinge, keys below it.
        Column(Modifier.fillMaxSize()) {
            canvas(Modifier.height(split).fillMaxWidth().background(TermBg).statusBarsPadding())
            Surface(Modifier.weight(1f).fillMaxWidth(), tonalElevation = 2.dp) {
                Column(Modifier.imePadding().navigationBarsPadding().padding(top = 8.dp)) {
                    Row(Modifier.padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (onBack != null) IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "返回") }
                        Column(Modifier.weight(1f)) {
                            Text(title, maxLines = 1, style = MaterialTheme.typography.titleMedium)
                            Text(modeLabel(view.mode, view.driver, view.reason), style = MaterialTheme.typography.labelMedium,
                                color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                        if (driving) TextButton(onClick = { model.release() }) { Text("放手") }
                    }
                    if (driving) {
                        KeyBar(model)
                    } else if (canDrive) {
                        Button(onClick = takeOver, Modifier.padding(16.dp).fillMaxWidth()) { Text("接管，在这里打字") }
                    }
                }
            }
        }
        return
    }

    Scaffold(
        topBar = {
            TopAppBar(
                navigationIcon = { if (onBack != null) IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "返回") } },
                title = {
                    Column {
                        Text(title, maxLines = 1)
                        Text(modeLabel(view.mode, view.driver, view.reason), style = MaterialTheme.typography.labelMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                },
                actions = {
                    when {
                        driving -> TextButton(onClick = { model.release() }) { Text("放手") }
                        canDrive -> TextButton(onClick = takeOver) { Text("接管") }
                    }
                },
            )
        },
        bottomBar = {
            if (driving) Column(Modifier.imePadding().navigationBarsPadding()) { KeyBar(model) }
        },
    ) { pad ->
        canvas(Modifier.fillMaxSize().padding(pad))
    }
}

private fun modeLabel(mode: TerminalMode, driver: String, reason: String): String = when (mode) {
    TerminalMode.TERMINAL_MODE_MIRROR -> if (driver.isNotBlank()) "镜像 · $driver 在操作" else "镜像"
    TerminalMode.TERMINAL_MODE_CONTROL -> "接管中"
    TerminalMode.TERMINAL_MODE_BUSY -> "电脑上有程序占着"
    TerminalMode.TERMINAL_MODE_TAKEN -> if (reason == "program") "被电脑上的程序接管了" else "被 $driver 接管了"
    TerminalMode.TERMINAL_MODE_UNSUPPORTED -> "这台机器不支持终端流"
    TerminalMode.TERMINAL_MODE_ENDED -> "已结束"
    else -> "连接中"
}

@Composable
private fun Banner(mode: TerminalMode, reason: String, note: String?, onForce: () -> Unit, onReopen: () -> Unit) {
    val text = when (mode) {
        TerminalMode.TERMINAL_MODE_BUSY -> "电脑上有程序占着这个终端。现在是镜像。"
        TerminalMode.TERMINAL_MODE_ENDED -> when (reason) {
            "session_gone" -> "会话已经不在了。"
            "env_offline" -> "那台机器离线了。"
            "lease_expired" -> "连接超时，终端已关闭。"
            else -> "终端已结束。"
        }
        TerminalMode.TERMINAL_MODE_UNSUPPORTED -> "这台机器上的 herdr 不支持终端流。"
        else -> note
    } ?: return
    Surface(color = MaterialTheme.colorScheme.surfaceVariant) {
        Row(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(text, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall)
            when (mode) {
                TerminalMode.TERMINAL_MODE_BUSY -> TextButton(onClick = onForce) { Text("强制接管") }
                TerminalMode.TERMINAL_MODE_ENDED -> if (reason != "session_gone") TextButton(onClick = onReopen) { Text("重新连接") }
                else -> {}
            }
        }
    }
}

/**
 * Draws the grid. Watching, the font shrinks to fit the width (and scrolls
 * sideways past the smallest size); driving, it stays readable and the grid
 * takes this view's size, reported through onFit.
 */
@Composable
fun TerminalCanvas(
    grid: Grid,
    version: Long,
    driving: Boolean,
    modifier: Modifier = Modifier,
    onFit: (Int, Int) -> Unit = { _, _ -> },
    onScroll: (Int) -> Unit = {},
) {
    val measurer = rememberTextMeasurer(cacheSize = 256)
    val density = LocalDensity.current
    BoxWithConstraints(modifier) {
        // Cell size at a font size, from 100 characters for sub-pixel
        // precision: glyph advances do not scale linearly at small sizes,
        // and an error adds up along a run of text.
        fun metrics(sp: Float): Pair<Float, Float> {
            val m = measurer.measure("M".repeat(100), TextStyle(fontFamily = FontFamily.Monospace, fontSize = sp.sp), softWrap = false)
            return m.size.width / 100f to m.size.height.toFloat()
        }
        val (cellW0, cellH0) = remember(density) { metrics(CONTROL_SP) }
        val widthPx = constraints.maxWidth.toFloat()
        val heightPx = constraints.maxHeight.toFloat()
        // The size the grid would have at the control font size.
        val fitCols = (widthPx / cellW0).toInt().coerceAtLeast(20)
        val fitRows = (heightPx / cellH0).toInt().coerceAtLeast(5)
        LaunchedEffect(fitCols, fitRows) {
            delay(150)
            onFit(fitCols, fitRows)
        }
        // Watching: the largest size whose grid fits the width.
        val (sp, cell) = remember(driving, grid.cols, widthPx, density) {
            if (driving) return@remember CONTROL_SP to (cellW0 to cellH0)
            var size = (CONTROL_SP * widthPx / (grid.cols * cellW0)).coerceIn(MIN_SP, MAX_SP)
            var m = metrics(size)
            repeat(3) {
                if (grid.cols * m.first <= widthPx || size <= MIN_SP) return@remember size to m
                size = (size * widthPx / (grid.cols * m.first) * 0.995f).coerceAtLeast(MIN_SP)
                m = metrics(size)
            }
            size to m
        }
        val (cellW, cellH) = cell
        val gridW = with(density) { (grid.cols * cellW).toDp() }
        val gridH = with(density) { (grid.rows * cellH).toDp() }
        val scroll = rememberScrollState()
        Box(Modifier.fillMaxSize().horizontalScroll(scroll, enabled = !driving)) {
            var dragged by remember { mutableStateOf(0f) }
            Canvas(
                Modifier.size(gridW, gridH).pointerInput(driving, cellH) {
                    if (!driving) return@pointerInput
                    detectVerticalDragGestures(onDragEnd = { dragged = 0f }) { _, dy ->
                        dragged += dy
                        val lines = (dragged / cellH).toInt()
                        if (lines != 0) {
                            onScroll(-lines)
                            dragged -= lines * cellH
                        }
                    }
                },
            ) {
                @Suppress("UNUSED_EXPRESSION") version // redraw on every frame
                drawRect(TermBg)
                val base = TextStyle(fontFamily = FontFamily.Monospace, fontSize = sp.sp)
                for (r in 0 until grid.rows) {
                    var c = 0
                    while (c < grid.cols) {
                        val st = grid.style(r, c)
                        val txt = grid.text(r, c)
                        val wide = txt.isNotEmpty() && c + 1 < grid.cols && grid.text(r, c + 1).isEmpty()
                        // A run of narrow cells with the same style.
                        var end = c + 1
                        if (!wide && txt.length == 1 && txt[0].code < 0x80) {
                            while (end < grid.cols && grid.style(r, end) == st && grid.text(r, end).let { it.length == 1 && it[0].code < 0x80 }) end++
                        }
                        val span = if (wide) 2 else end - c
                        var fg = TermColor.toRgb(st.fg)?.let { Color(0xFF000000 or it.toLong()) } ?: TermFg
                        var bg = TermColor.toRgb(st.bg)?.let { Color(0xFF000000 or it.toLong()) }
                        if (st.inverse) {
                            val f = fg
                            fg = bg ?: TermBg
                            bg = f
                        }
                        val x = c * cellW
                        val y = r * cellH
                        if (bg != null) drawRect(bg, Offset(x, y), Size(span * cellW, cellH))
                        val s = if (wide) txt else (c until end).joinToString("") { grid.text(r, it) }
                        if (s.isNotBlank() && !st.hidden) {
                            drawText(
                                measurer, s, Offset(x, y),
                                base.copy(
                                    color = if (st.dim) fg.copy(alpha = 0.6f) else fg,
                                    fontWeight = if (st.bold) FontWeight.Bold else FontWeight.Normal,
                                    fontStyle = if (st.italic) FontStyle.Italic else FontStyle.Normal,
                                    textDecoration = when {
                                        st.underline && st.strike -> TextDecoration.combine(listOf(TextDecoration.Underline, TextDecoration.LineThrough))
                                        st.underline -> TextDecoration.Underline
                                        st.strike -> TextDecoration.LineThrough
                                        else -> null
                                    },
                                ),
                                softWrap = false,
                            )
                        }
                        c += span
                    }
                }
                if (grid.cursorVisible) {
                    drawRect(TermFg, Offset(grid.cursorCol * cellW, grid.cursorRow * cellH), Size(cellW, cellH), style = Stroke(2f))
                }
            }
        }
    }
}

/**
 * Keys a phone keyboard lacks, and a box for text (IME composition sent in
 * one piece). Ctrl applies to the next character: tap once for one key,
 * twice to keep it on (docs/architecture.md §5.5).
 */
@Composable
private fun KeyBar(model: TerminalModel) {
    var text by remember { mutableStateOf("") }
    var ctrl by remember { mutableStateOf(0) } // 0 off, 1 once, 2 locked
    fun send(bytes: ByteArray) = model.input(bytes)
    fun key(seq: String) = send(seq.toByteArray())
    Surface(tonalElevation = 3.dp) {
        Column(Modifier.fillMaxWidth().padding(horizontal = 8.dp, vertical = 4.dp)) {
            Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                FilterChip(selected = ctrl > 0, onClick = { ctrl = (ctrl + 1) % 3 },
                    label = { Text(if (ctrl == 2) "Ctrl 🔒" else "Ctrl") })
                for ((label, seq) in listOf(
                    "Esc" to "\u001b", "Tab" to "\t", "⇧Tab" to "\u001b[Z", "↑" to "\u001b[A", "↓" to "\u001b[B",
                    "←" to "\u001b[D", "→" to "\u001b[C", "↵" to "\r", "^C" to "\u0003", "⌫" to "\u007f",
                )) {
                    Button(onClick = { key(seq) }, contentPadding = androidx.compose.foundation.layout.PaddingValues(horizontal = 10.dp)) { Text(label) }
                }
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                OutlinedTextField(text, { text = it }, Modifier.weight(1f), singleLine = true,
                    placeholder = { Text(if (ctrl > 0) "Ctrl + 一个字母" else "输入，发送后按 ↵ 提交") })
                IconButton(onClick = {
                    if (text.isEmpty()) return@IconButton
                    if (ctrl > 0) {
                        // Ctrl+letter is the letter's code & 0x1F.
                        val c = text[0].lowercaseChar()
                        if (c in 'a'..'z' || c in "@[\\]^_") send(byteArrayOf((c.code and 0x1F).toByte()))
                        if (ctrl == 1) ctrl = 0
                    } else {
                        send(text.toByteArray())
                    }
                    text = ""
                }) { Icon(Icons.AutoMirrored.Filled.Send, "发送") }
            }
        }
    }
}
