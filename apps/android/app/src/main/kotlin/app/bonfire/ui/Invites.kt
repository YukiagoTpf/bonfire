package app.bonfire.ui

import android.content.Intent
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.ContentCopy
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material.icons.rounded.Share
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.platform.LocalContext
import androidx.compose.foundation.selection.toggleable
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import bonfire.v1.Invite
import bonfire.v1.InviteKind
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.common.BitMatrix
import com.google.zxing.qrcode.QRCodeWriter
import com.google.zxing.qrcode.decoder.ErrorCorrectionLevel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/*
 * Adding computers and devices from the app (docs/protocol.md §9.7): a
 * one-time code, good for 10 minutes, as a line to paste on the computer or
 * a QR code for the phone.
 */

/** "9:42 后失效", or "" once it has. */
fun expiresIn(expiresAt: Long, now: Long): String {
    val s = (expiresAt - now) / 1000
    if (s <= 0) return ""
    return "%d:%02d 后失效".format(s / 60, s % 60)
}

/** Now, every second: for the countdown. */
@Composable
private fun rememberClock(): Long {
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(Unit) {
        while (true) {
            delay(1_000)
            now = System.currentTimeMillis()
        }
    }
    return now
}

@Composable
private fun rememberCopy(): (String) -> Unit {
    val clipboard = LocalClipboardManager.current
    return { text -> clipboard.setText(AnnotatedString(text)) }
}

@Composable
private fun rememberShare(): (String) -> Unit {
    val context = LocalContext.current
    return { text ->
        val send = Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, text)
        context.startActivity(Intent.createChooser(send, null))
    }
}

/** A command or link to paste: monospace, selectable, with copy and share on its right (docs/ui-guidelines.md 1.1). */
@Composable
private fun CommandBox(text: String, what: String, modifier: Modifier = Modifier) {
    val p = palette
    val copy = rememberCopy()
    val share = rememberShare()
    Row(modifier.fillMaxWidth().cardSlice(true, true, p.card).padding(start = RowPadH, end = Space.xs, top = Space.m, bottom = Space.m),
        verticalAlignment = Alignment.CenterVertically) {
        SelectionContainer(Modifier.weight(1f).padding(vertical = Space.xs)) { Text(text, style = Mono, color = p.text) }
        SmallIconButton(Icons.Rounded.ContentCopy, "复制$what", { copy(text) })
        SmallIconButton(Icons.Rounded.Share, "分享$what", { share(text) })
    }
}

/** The countdown, or that it ran out and a new code; [waiting] adds "等电脑连上…" with a spinner. */
@Composable
private fun CodeState(invite: Invite, now: Long, waiting: String?, onAgain: () -> Unit, busy: Boolean) {
    val p = palette
    val left = expiresIn(invite.expires_at_ms, now)
    if (left.isEmpty()) {
        NoticeLine("码过期了，再生成一个", NoticeKind.WARNING, onRetry = if (busy) null else onAgain, retryLabel = "重新生成配对码")
        return
    }
    Row(Modifier.fillMaxWidth().padding(horizontal = Space.xs).semantics { liveRegion = LiveRegionMode.Polite },
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Space.m)) {
        if (waiting != null) {
            CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = p.textSecondary)
            Text(waiting, style = MaterialTheme.typography.bodyMedium, color = p.text, modifier = Modifier.weight(1f))
        } else {
            Spacer(Modifier.weight(1f))
        }
        Text(left, style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
    }
}

/** A name for the new computer or device, then the button that makes the code. */
@Composable
private fun NameStep(
    name: String, onName: (String) -> Unit, placeholder: String, button: String, busy: Boolean, error: String?, onMake: () -> Unit,
    extra: @Composable () -> Unit = {},
) {
    val p = palette
    Column(verticalArrangement = Arrangement.spacedBy(Space.l)) {
        Text("名字", style = MaterialTheme.typography.labelLarge, color = p.textSecondary, modifier = Modifier.padding(horizontal = Space.xs))
        WellField(name, onName, placeholder, onDone = { if (name.isNotBlank() && !busy) onMake() })
        extra()
        error?.let { NoticeLine(it, NoticeKind.ERROR) }
        Capsule(button, onMake, emphasized = true, enabled = name.isNotBlank(), busy = busy)
    }
}

/**
 * 添加电脑 (docs/protocol.md §9.7): which system, a line to paste there,
 * then waiting for it to join; once it has, its checklist and what to do
 * first. [first] when it is the hub's first computer.
 */
@Composable
fun AddMachinePage(
    hubs: Hubs, live: List<HubState>, hubId: String, first: Boolean, onBack: () -> Unit,
    onAskKeeper: (() -> Unit)?, onNewSession: ((machineId: String) -> Unit)?,
) {
    val p = palette
    val scope = rememberCoroutineScope()
    val now = rememberClock()
    val h = live.firstOrNull { it.account.hubId == hubId }
    var windows by rememberSaveable { mutableStateOf(false) }
    var name by rememberSaveable { mutableStateOf("my-computer") }
    var invite by remember { mutableStateOf<Invite?>(null) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    // The computers there were when the code was made: a new one is the one that joined.
    var known by rememberSaveable { mutableStateOf<List<String>?>(null) }
    val joined = known?.let { k -> h?.fleet?.machines?.values?.firstOrNull { it.machine_id !in k } }

    fun make() {
        if (busy) return
        busy = true
        error = null
        scope.launch {
            hubs.createInvite(hubId, InviteKind.INVITE_KIND_MACHINE, name.trim())
                .onSuccess { invite = it; known = h?.fleet?.machines?.keys?.toList().orEmpty() }
                .onFailure { error = it.message }
            busy = false
        }
    }

    Column(Modifier.fillMaxSize().background(p.page)) {
        PageHeader(if (joined != null) "${joined.name} 连上了" else if (first) "添加第一台电脑" else "添加电脑", onBack,
            subtitle = { h?.let { Text(it.account.hubName.ifBlank { hubId }, style = MaterialTheme.typography.labelSmall, color = p.textSecondary) } })
        LazyColumn(
            Modifier.widthIn(max = 720.dp).fillMaxSize(),
            contentPadding = PaddingValues(start = Space.xl, end = Space.xl, top = Space.s, bottom = Space.xxxl),
            verticalArrangement = Arrangement.spacedBy(Space.l),
        ) {
            if (joined != null) {
                item("joined") {
                    Text("这台电脑上的情况：", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary, modifier = Modifier.padding(horizontal = Space.xs))
                }
                item("setup") { SetupList(setupOf(h, joined.machine_id)) }
                item("next") {
                    Row(Modifier.padding(top = Space.m), horizontalArrangement = Arrangement.spacedBy(Space.m)) {
                        if (onAskKeeper != null) Capsule("跟 Keeper 说第一件事", onAskKeeper, emphasized = true)
                        if (onNewSession != null) Capsule("自己开一个会话", { onNewSession(joined.machine_id) }, emphasized = onAskKeeper == null)
                    }
                }
                return@LazyColumn
            }
            item("os") {
                SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
                    SegmentedButton(!windows, { windows = false }, SegmentedButtonDefaults.itemShape(0, 2)) { Text("macOS · Linux") }
                    SegmentedButton(windows, { windows = true }, SegmentedButtonDefaults.itemShape(1, 2)) { Text("Windows") }
                }
            }
            val inv = invite
            if (inv == null) {
                item("name") { NameStep(name, { name = it }, "比如 my-mac", "生成命令", busy, error, ::make) }
                return@LazyColumn
            }
            item("how") {
                Text(
                    if (windows) "在那台电脑上打开 PowerShell（cmd 里先输入 powershell），贴进去回车：" else "在那台电脑上打开终端，贴进去回车：",
                    style = MaterialTheme.typography.bodyMedium, color = p.textSecondary, modifier = Modifier.padding(horizontal = Space.xs),
                )
            }
            item("cmd") { CommandBox(if (windows) inv.install_ps1 else inv.install_sh, "安装命令") }
            item("state") { CodeState(inv, now, "等电脑连上…", ::make, busy) }
            if (inv.cli.isNotBlank()) {
                item("cli") {
                    Column(Modifier.padding(top = Space.l), verticalArrangement = Arrangement.spacedBy(Space.m)) {
                        Text("已经装了 bonfire 的电脑：", style = MaterialTheme.typography.bodySmall, color = p.textSecondary, modifier = Modifier.padding(horizontal = Space.xs))
                        CommandBox(inv.cli, "配对命令")
                    }
                }
            }
            error?.let { e -> item("err") { NoticeLine(e, NoticeKind.ERROR) } }
            item("end") { Spacer(Modifier.navigationBarsPadding()) }
        }
    }
}

/**
 * 添加设备 (docs/protocol.md §9.7): a QR code for the new phone or tablet
 * to scan, its link, the line for a command-line client; optionally a
 * limited device (docs/architecture.md §13.2).
 */
@Composable
fun AddDevicePage(hubs: Hubs, live: List<HubState>, hubId: String, onBack: () -> Unit) {
    val p = palette
    val scope = rememberCoroutineScope()
    val now = rememberClock()
    val h = live.firstOrNull { it.account.hubId == hubId }
    var name by rememberSaveable { mutableStateOf("phone") }
    var limited by rememberSaveable { mutableStateOf(false) }
    var invite by remember { mutableStateOf<Invite?>(null) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }

    fun make() {
        if (busy) return
        busy = true
        error = null
        scope.launch {
            hubs.createInvite(hubId, InviteKind.INVITE_KIND_DEVICE, name.trim(), limited).onSuccess { invite = it }.onFailure { error = it.message }
            busy = false
        }
    }

    Column(Modifier.fillMaxSize().background(p.page)) {
        PageHeader("添加设备", onBack, subtitle = { h?.let { Text(it.account.hubName.ifBlank { hubId }, style = MaterialTheme.typography.labelSmall, color = p.textSecondary) } })
        LazyColumn(
            Modifier.widthIn(max = 560.dp).fillMaxSize(),
            contentPadding = PaddingValues(start = Space.xl, end = Space.xl, top = Space.s, bottom = Space.xxxl),
            verticalArrangement = Arrangement.spacedBy(Space.l),
        ) {
            val inv = invite
            if (inv == null) {
                item("name") {
                    NameStep(name, { name = it }, "比如 ipad", "生成二维码", busy, error, ::make) {
                        // The whole row flips it (ui-guidelines 1.4, 2.3).
                        Row(
                            Modifier.fillMaxWidth().cardSlice(true, true, p.card)
                                .toggleable(limited, role = Role.Switch, onValueChange = { limited = it })
                                .padding(horizontal = RowPadH, vertical = Space.m),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
                                Text("受限设备", style = MaterialTheme.typography.bodyLarge)
                                Text("能看、回答、发消息；不能新建或结束会话、接管终端", style = MaterialTheme.typography.bodySmall, color = p.textSecondary)
                            }
                            Switch(limited, null)
                        }
                    }
                }
                return@LazyColumn
            }
            item("how") {
                Text("在新设备的 Bonfire 里点「扫码配对」：", style = MaterialTheme.typography.bodyMedium, color = p.textSecondary,
                    modifier = Modifier.padding(horizontal = Space.xs))
            }
            item("qr") {
                val expired = expiresIn(inv.expires_at_ms, now).isEmpty()
                Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                    QrCode(inv.link, "${name.trim()} 的配对二维码", Modifier.widthIn(max = 280.dp).fillMaxWidth(),
                        faded = expired)
                }
            }
            item("state") { CodeState(inv, now, null, ::make, busy) }
            item("link") { CommandBox(inv.link, "配对链接") }
            if (inv.cli.isNotBlank()) {
                item("cli") {
                    Column(Modifier.padding(top = Space.l), verticalArrangement = Arrangement.spacedBy(Space.m)) {
                        Text("命令行客户端：", style = MaterialTheme.typography.bodySmall, color = p.textSecondary, modifier = Modifier.padding(horizontal = Space.xs))
                        CommandBox(inv.cli, "配对命令")
                    }
                }
            }
            error?.let { e -> item("err") { NoticeLine(e, NoticeKind.ERROR) } }
            item("end") { Spacer(Modifier.navigationBarsPadding()) }
        }
    }
}

/** [text] as a QR code: dark on white whatever the theme, with its quiet zone, so that any camera reads it. */
@Composable
fun QrCode(text: String, description: String, modifier: Modifier = Modifier, faded: Boolean = false) {
    val matrix = remember(text) { qrMatrix(text) }
    Box(
        modifier.aspectRatio(1f).clip(RoundedCornerShape(16.dp)).background(Color.White).padding(16.dp)
            .semantics { contentDescription = description },
    ) {
        if (matrix == null) return@Box
        val ink = if (faded) Color.LightGray else Color.Black
        Canvas(Modifier.fillMaxSize()) {
            val cell = size.width / matrix.width
            for (y in 0 until matrix.height) for (x in 0 until matrix.width) {
                // A hair over a cell, so that neighbours meet without seams.
                if (matrix[x, y]) drawRect(ink, Offset(x * cell, y * cell), Size(cell + 0.5f, cell + 0.5f))
            }
        }
    }
}

private fun qrMatrix(text: String): BitMatrix? = runCatching {
    QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, 0, 0, mapOf(EncodeHintType.MARGIN to 0, EncodeHintType.ERROR_CORRECTION to ErrorCorrectionLevel.M))
}.getOrNull()
