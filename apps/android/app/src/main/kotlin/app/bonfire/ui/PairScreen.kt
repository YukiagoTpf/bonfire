package app.bonfire.ui

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.QrCodeScanner
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.rounded.ContentPaste
import androidx.compose.material.icons.rounded.LocalFireDepartment
import app.bonfire.ui.theme.palette
import androidx.compose.ui.unit.dp
import app.bonfire.data.ApproveLink
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.net.KindleLink
import app.bonfire.net.LocalNetwork
import app.bonfire.net.Pairing
import kotlinx.coroutines.launch

/** How to set up a Firelink (docs/deploy.md), in the project's repository. */
const val DEPLOY_GUIDE = "https://github.com/YukiagoTpf/bonfire/blob/main/docs/deploy.md"

/**
 * Kindle: pair this phone with a hub by scanning the QR code that
 * `firelink kindle device` prints, or by pasting its link
 * (docs/architecture.md §13.3); also handles `bonfire://approve` sign-in QR
 * codes against already-paired spaces (docs/protocol.md §9.8).
 */
@Composable
fun PairScreen(
    hubs: Hubs,
    pairedStates: List<HubState>,
    incoming: KindleLink?,
    incomingApprove: ApproveLink? = null,
    onDone: () -> Unit,
    onCancel: (() -> Unit)?,
    onApproveHandled: () -> Unit = {},
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var text by remember { mutableStateOf("") }
    var link by remember { mutableStateOf(incoming) }
    var approveTarget by remember { mutableStateOf<PairRequestSheetTarget?>(null) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var pasting by remember { mutableStateOf(false) }
    val clipboard = LocalClipboardManager.current

    fun handleApprove(approve: ApproveLink) {
        error = null
        when (val resolved = resolveApproveTarget(approve, pairedStates)) {
            is PairRequestSheetTarget.Failed -> error = resolved.message
            else -> approveTarget = resolved
        }
    }

    LaunchedEffect(incoming) { if (incoming != null) link = incoming }
    LaunchedEffect(incomingApprove) {
        if (incomingApprove != null) {
            handleApprove(incomingApprove)
            onApproveHandled()
        }
    }

    fun redeem(k: KindleLink) {
        busy = true
        error = null
        scope.launch {
            try {
                hubs.pair(k)
                onDone()
            } catch (e: Exception) {
                error = if (LocalNetwork.missing(context, k.hubUrl, k.pin)) "要允许 Bonfire 访问本地网络，才能连上内网里的 Firelink"
                else "没配对上：" + (e.message ?: "检查链接，再试一次")
            } finally {
                busy = false
            }
        }
    }

    // A hub in the local network: ask first (Android 17), then pair either way.
    var asking by remember { mutableStateOf<KindleLink?>(null) }
    val askLocal = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        asking?.let(::redeem)
        asking = null
    }

    fun pair(k: KindleLink) {
        if (LocalNetwork.missing(context, k.hubUrl, k.pin)) {
            asking = k
            askLocal.launch(LocalNetwork.PERMISSION)
        } else {
            redeem(k)
        }
    }

    Column(
        Modifier.fillMaxSize().safeDrawingPadding().padding(24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        Column(Modifier.widthIn(max = 480.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            val firstRun = onCancel == null
            if (firstRun) {
                Icon(Icons.Rounded.LocalFireDepartment, null, tint = palette.ember, modifier = Modifier.size(40.dp))
                Text("Bonfire", style = MaterialTheme.typography.headlineMedium)
                Text(
                    "在手机上看着、指挥各台电脑上的 coding agent。先和你的 Firelink 配对。",
                    style = MaterialTheme.typography.bodyLarge, color = palette.textSecondary,
                )
            } else {
                Text("添加 Firelink", style = MaterialTheme.typography.headlineMedium)
            }
            Text(
                "配对码在已配对的 Bonfire「电脑 › 管理 › 添加设备」里，或者在 Firelink 上运行 firelink kindle device <名字>。",
                style = MaterialTheme.typography.bodySmall, color = palette.textSecondary,
            )
            val targetSheet = approveTarget
            if (targetSheet != null) {
                PairRequestApprovalSheet(
                    target = targetSheet,
                    hubs = hubs,
                    onDismiss = { approveTarget = null },
                    onAnswered = {
                        val answeredHub = targetSheet.hubId
                        approveTarget = null
                        if (answeredHub.isNotEmpty()) hubs.selectHub(answeredHub)
                        onDone()
                    },
                )
            }
            val k = link
            if (k != null) {
                Text("要配对的 Firelink：", style = MaterialTheme.typography.labelLarge)
                Text(k.hubUrl, style = MaterialTheme.typography.bodyLarge)
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Capsule("配对", { pair(k) }, emphasized = true, enabled = !busy, busy = busy)
                    Capsule("换一个", { link = null }, enabled = !busy)
                }
            } else {
                Button(
                    onClick = {
                        scanQrCode(
                            context,
                            onScanned = { raw ->
                                val kindleLink = Pairing.parse(raw)
                                val approve = if (kindleLink == null) Pairing.parseApprove(raw) else null
                                when {
                                    kindleLink != null -> { error = null; link = kindleLink }
                                    approve != null -> handleApprove(approve)
                                    else -> error = "这不是 Bonfire 的二维码"
                                }
                            },
                            onFailure = { error = it },
                        )
                    },
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Icon(Icons.Default.QrCodeScanner, contentDescription = null)
                    Spacer(Modifier.padding(4.dp))
                    Text("扫码配对")
                }
                if (!pasting) {
                    OutlinedButton(
                        onClick = {
                            // The clipboard first: most of the time the link is there.
                            val clip = clipboard.getText()?.text.orEmpty()
                            val kindleLink = Pairing.parse(clip.trim())
                            val approve = if (kindleLink == null) Pairing.parseApprove(clip.trim()) else null
                            when {
                                kindleLink != null -> { error = null; link = kindleLink }
                                approve != null -> handleApprove(approve)
                                else -> { text = ""; pasting = true }
                            }
                        },
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Icon(Icons.Rounded.ContentPaste, contentDescription = null)
                        Spacer(Modifier.padding(4.dp))
                        Text("粘贴配对链接")
                    }
                } else {
                    Text("剪贴板里没有配对链接，贴在这里：", style = MaterialTheme.typography.bodySmall, color = palette.textSecondary)
                    WellField(text, { text = it }, "bonfire://kindle?…")
                    Capsule("继续", {
                        val trimmed = text.trim()
                        val kindleLink = Pairing.parse(trimmed)
                        val approve = if (kindleLink == null) Pairing.parseApprove(trimmed) else null
                        when {
                            kindleLink != null -> { error = null; link = kindleLink }
                            approve != null -> handleApprove(approve)
                            trimmed.startsWith("bonfire://approve", ignoreCase = true) ->
                                error = "链接格式不对，应该是 bonfire://approve?hub=…&req=…&code=…"
                            else -> error = "链接格式不对，应该是 bonfire://kindle?hub=…&code=…"
                        }
                    }, enabled = text.isNotBlank())
                }
                if (firstRun) {
                    val uri = LocalUriHandler.current
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text("还没有 Firelink？", style = MaterialTheme.typography.bodySmall, color = palette.textSecondary)
                        TextLink("看部署说明", { uri.openUri(DEPLOY_GUIDE) })
                    }
                }
            }
            error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            if (onCancel != null) {
                Spacer(Modifier.height(8.dp))
                Capsule("取消", onCancel)
            }
        }
    }
}
