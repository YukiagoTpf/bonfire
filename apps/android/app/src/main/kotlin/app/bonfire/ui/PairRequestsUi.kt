package app.bonfire.ui

import android.content.Context
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Devices
import androidx.compose.material.icons.rounded.Warning
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.bonfire.data.ApproveLink
import app.bonfire.data.HubState
import app.bonfire.data.Hubs
import app.bonfire.data.SpaceMatch
import app.bonfire.data.Spaces
import app.bonfire.data.matchSpaceForApprove
import app.bonfire.data.pairRequestDeviceSubtitle
import app.bonfire.data.pairRequestOriginText
import app.bonfire.ui.theme.Mono
import app.bonfire.ui.theme.Radius
import app.bonfire.ui.theme.Space
import app.bonfire.ui.theme.palette
import bonfire.v1.PairRequest
import bonfire.v1.PairRequestOrigin
import com.google.mlkit.vision.barcode.common.Barcode
import com.google.mlkit.vision.codescanner.GmsBarcodeScannerOptions
import com.google.mlkit.vision.codescanner.GmsBarcodeScanning
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** What opens [PairRequestApprovalSheet]: an in-memory request, a hub lookup (QR/push), or an error notice. */
sealed interface PairRequestSheetTarget {
    val hubId: String
    val spaceName: String

    data class Direct(
        override val hubId: String,
        override val spaceName: String,
        val request: PairRequest,
        val initialLimited: Boolean = false,
    ) : PairRequestSheetTarget

    data class Lookup(
        override val hubId: String,
        override val spaceName: String,
        val requestId: String,
        /** Non-null when opened via a scanned/deep-linked `bonfire://approve` QR link. */
        val expectedCode: String? = null,
    ) : PairRequestSheetTarget

    data class Failed(
        val message: String,
    ) : PairRequestSheetTarget {
        override val hubId: String = ""
        override val spaceName: String = ""
    }
}

/** Maps a scanned or pasted `bonfire://approve` link against all paired spaces into a sheet target. */
fun resolveApproveTarget(link: ApproveLink, states: List<HubState>): PairRequestSheetTarget =
    when (val match = matchSpaceForApprove(link, states)) {
        SpaceMatch.NotPaired -> PairRequestSheetTarget.Failed("这台手机没有连这个 Firelink")
        is SpaceMatch.NotOwner -> PairRequestSheetTarget.Failed("只有 owner 设备能批准登录")
        is SpaceMatch.Matched -> PairRequestSheetTarget.Lookup(
            hubId = match.hub.account.hubId,
            spaceName = Spaces.spaceName(match.hub),
            requestId = link.req,
            expectedCode = link.code,
        )
    }

/** Maps a tapped `pair_request` notification into a sheet target. */
fun resolvePushPairRequestTarget(hubId: String, requestId: String, states: List<HubState>): PairRequestSheetTarget {
    val hub = states.firstOrNull { it.account.hubId == hubId }
        ?: return PairRequestSheetTarget.Failed("这台手机没有连这个 Firelink")
    if (hub.account.role != "owner") {
        return PairRequestSheetTarget.Failed("只有 owner 设备能批准登录")
    }
    return PairRequestSheetTarget.Lookup(
        hubId = hub.account.hubId,
        spaceName = Spaces.spaceName(hub),
        requestId = requestId,
        expectedCode = null,
    )
}

/** Launches the ML Kit QR scanner and returns the raw scanned string. */
fun scanQrCode(context: Context, onScanned: (String) -> Unit, onFailure: (String) -> Unit) {
    val opts = GmsBarcodeScannerOptions.Builder().setBarcodeFormats(Barcode.FORMAT_QR_CODE).build()
    GmsBarcodeScanning.getClient(context, opts).startScan()
        .addOnSuccessListener { code -> onScanned(code.rawValue.orEmpty()) }
        .addOnFailureListener { onFailure("扫码失败：${it.message}") }
}

private fun digitsSpeech(code: String): String = "核对码 ${code.toCharArray().joinToString(" ")}"

@Composable
private fun MatchCodeBadge(code: String, modifier: Modifier = Modifier) {
    val p = palette
    Column(
        modifier
            .clip(RoundedCornerShape(Radius.control))
            .background(p.well)
            .padding(horizontal = Space.l, vertical = Space.s)
            .semantics(mergeDescendants = true) { contentDescription = digitsSpeech(code) },
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Text("核对数字", style = MaterialTheme.typography.labelSmall, color = p.textSecondary, maxLines = 1)
        Text(
            code,
            style = Mono.copy(fontSize = 18.sp, lineHeight = 22.sp, fontWeight = FontWeight.SemiBold, letterSpacing = 2.sp),
            color = p.text,
            maxLines = 1,
        )
    }
}

/**
 * Pending sign-in request card shown on the active space's home screen to owners (docs/protocol.md §9.8).
 * Includes name, origin ("来自已连接的电脑 <机器名>" or "来自 <IP>"), 4-digit match code, 允许 / 拒绝,
 * and a "受限设备" switch defaulting off; tapping opens [PairRequestApprovalSheet].
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun PairRequestHomeCard(
    req: PairRequest,
    onOpen: (limited: Boolean) -> Unit,
    onAnswer: suspend (approve: Boolean, limited: Boolean) -> String?,
    modifier: Modifier = Modifier,
) {
    val p = palette
    val large = largeText()
    val scope = rememberCoroutineScope()
    var limited by rememberSaveable(req.request_id) { mutableStateOf(false) }
    var sending by remember(req.request_id) { mutableStateOf<Boolean?>(null) }
    var error by remember(req.request_id) { mutableStateOf<String?>(null) }

    fun submit(approve: Boolean) {
        if (sending != null) return
        sending = approve
        error = null
        scope.launch {
            try {
                val err = onAnswer(approve, limited)
                if (err != null) error = err
            } catch (e: CancellationException) {
                throw e
            } finally {
                sending = null
            }
        }
    }

    val title = req.name.ifBlank { "桌面端" }
    val sub = pairRequestDeviceSubtitle(req)
    val labelLine = if (sub.isNotEmpty()) "登录请求 · $sub" else "登录请求"

    Column(
        modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(Radius.brief))
            .background(p.card)
            .clickable(enabled = sending == null, onClickLabel = "查看登录请求详情") { onOpen(limited) }
            .padding(Space.xl),
        verticalArrangement = Arrangement.spacedBy(Space.m),
    ) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.Top,
            horizontalArrangement = Arrangement.spacedBy(Space.l),
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Space.xs),
                ) {
                    Icon(Icons.Rounded.Devices, null, tint = p.textSecondary, modifier = Modifier.size(14.dp))
                    Text(
                        labelLine,
                        style = MaterialTheme.typography.labelSmall,
                        color = p.textSecondary,
                        maxLines = if (large) 2 else 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Text(
                    title,
                    style = MaterialTheme.typography.titleMedium,
                    color = p.text,
                    maxLines = if (large) 2 else 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    pairRequestOriginText(req),
                    style = MaterialTheme.typography.bodySmall,
                    color = p.textSecondary,
                    maxLines = if (large) 3 else 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (!large && req.match_code.isNotBlank()) {
                MatchCodeBadge(req.match_code)
            }
        }

        if (large && req.match_code.isNotBlank()) {
            MatchCodeBadge(req.match_code)
        }

        if (req.origin != PairRequestOrigin.PAIR_REQUEST_ORIGIN_MACHINE) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Space.xs),
            ) {
                Icon(Icons.Rounded.Warning, null, tint = p.warning, modifier = Modifier.size(15.dp))
                Text(
                    "只批准你面前这台电脑上的请求",
                    style = MaterialTheme.typography.bodySmall,
                    color = p.textSecondary,
                    maxLines = if (large) 3 else 2,
                )
            }
        }

        Hairline()

        // Whole row toggles the switch (docs/ui-guidelines.md 1.4, 2.3).
        Row(
            Modifier
                .fillMaxWidth()
                .heightIn(min = 44.dp)
                .toggleable(limited, enabled = sending == null, role = Role.Switch, onValueChange = { limited = it }),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Space.m),
        ) {
            Column(Modifier.weight(1f)) {
                Text("受限设备", style = MaterialTheme.typography.bodyMedium, color = p.text)
                Text("桌面端要关掉此项才能管理电脑", style = MaterialTheme.typography.labelSmall, color = p.textSecondary)
            }
            Switch(checked = limited, onCheckedChange = null, enabled = sending == null)
        }

        error?.let { msg ->
            NoticeLine(msg, NoticeKind.ERROR, filled = false, onDismiss = { error = null })
        }

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(Space.m),
            verticalArrangement = Arrangement.spacedBy(Space.m),
        ) {
            // Quiet chips on 现在 tab cards (docs/ui-guidelines.md 1.6).
            Capsule(
                label = "允许",
                onClick = { submit(approve = true) },
                emphasized = false,
                enabled = sending == null,
                busy = sending == true,
                description = "允许 $title 登录",
            )
            Capsule(
                label = "拒绝",
                onClick = { submit(approve = false) },
                emphasized = false,
                enabled = sending == null,
                busy = sending == false,
                description = "拒绝 $title 登录",
            )
        }
    }
}

/**
 * Approval sheet shared by card tap, QR scan (`bonfire://approve`), and `pair_request` push tap.
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun PairRequestApprovalSheet(
    target: PairRequestSheetTarget,
    hubs: Hubs,
    onDismiss: () -> Unit,
    onAnswered: () -> Unit,
) {
    val p = palette
    val large = largeText()
    val scope = rememberCoroutineScope()

    var retry by remember(target) { mutableIntStateOf(0) }
    var loading by remember(target) { mutableStateOf(target is PairRequestSheetTarget.Lookup) }
    var fetchError by remember(target) {
        mutableStateOf((target as? PairRequestSheetTarget.Failed)?.message)
    }
    var loaded by remember(target) {
        mutableStateOf((target as? PairRequestSheetTarget.Direct)?.request)
    }
    var limited by rememberSaveable(target.hubId, (target as? PairRequestSheetTarget.Direct)?.request?.request_id ?: (target as? PairRequestSheetTarget.Lookup)?.requestId.orEmpty()) {
        mutableStateOf((target as? PairRequestSheetTarget.Direct)?.initialLimited ?: false)
    }
    var sending by remember(target) { mutableStateOf<Boolean?>(null) }
    var submitError by remember(target) { mutableStateOf<String?>(null) }
    var doneText by remember(target) { mutableStateOf<String?>(null) }

    if (target is PairRequestSheetTarget.Lookup) {
        LaunchedEffect(target.hubId, target.requestId, retry) {
            loading = true
            fetchError = null
            hubs.getPairRequest(target.hubId, target.requestId)
                .onSuccess { req ->
                    val expected = target.expectedCode
                    if (!expected.isNullOrEmpty() && req.match_code.isNotEmpty() && req.match_code != expected) {
                        loaded = null
                        fetchError = "二维码里的核对码（$expected）和 Firelink（${req.match_code}）对不上"
                    } else {
                        loaded = req
                    }
                }
                .onFailure { err ->
                    loaded = null
                    fetchError = err.message ?: "没读到登录请求"
                }
            loading = false
        }
    }

    LaunchedEffect(doneText) {
        if (doneText != null) {
            delay(900)
            onAnswered()
        }
    }

    fun submit(approve: Boolean) {
        val req = loaded ?: return
        if (sending != null || doneText != null) return
        sending = approve
        submitError = null
        scope.launch {
            try {
                val err = hubs.answerPairRequest(target.hubId, req.request_id, approve, limited)
                if (err == null) {
                    doneText = if (approve) "已允许登录" else "已拒绝登录"
                } else {
                    submitError = err
                }
            } catch (e: CancellationException) {
                throw e
            } finally {
                sending = null
            }
        }
    }

    ModalBottomSheet(onDismissRequest = {
        if (doneText != null) onAnswered() else if (sending == null) onDismiss()
    }) {
        Column(
            Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .navigationBarsPadding()
                .padding(horizontal = Space.xl, vertical = Space.m),
            verticalArrangement = Arrangement.spacedBy(Space.l),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
                Text("登录请求", style = MaterialTheme.typography.titleLarge, color = p.text)
                if (target.spaceName.isNotBlank()) {
                    Text(target.spaceName, style = MaterialTheme.typography.labelMedium, color = p.textSecondary)
                }
            }

            when {
                loading -> {
                    NoticeLine("正在读取登录请求…", NoticeKind.PROGRESS, filled = false)
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                        Capsule("取消", onDismiss)
                    }
                }

                fetchError != null -> {
                    val msg = fetchError!!
                    NoticeLine(msg, NoticeKind.ERROR, filled = false)
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Space.m),
                        verticalArrangement = Arrangement.spacedBy(Space.m),
                    ) {
                        if (target is PairRequestSheetTarget.Lookup &&
                            (msg.startsWith("没连上") || msg.startsWith("Firelink 没回应") || msg.startsWith("没能"))
                        ) {
                            Capsule("重试", { retry++ }, emphasized = true)
                        }
                        Capsule("关闭", onDismiss)
                    }
                }

                loaded != null -> {
                    val req = loaded!!
                    if (req.match_code.isNotBlank()) {
                        Column(
                            Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(Radius.card))
                                .background(p.well)
                                .padding(horizontal = Space.xl, vertical = Space.l)
                                .semantics(mergeDescendants = true) { contentDescription = digitsSpeech(req.match_code) },
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(Space.xs),
                        ) {
                            Text(
                                "核对这 4 位数字和电脑屏幕上显示的一样",
                                style = MaterialTheme.typography.bodySmall,
                                color = p.textSecondary,
                            )
                            Text(
                                req.match_code,
                                style = MaterialTheme.typography.displaySmall.copy(
                                    fontFamily = FontFamily.Monospace,
                                    letterSpacing = 6.sp,
                                ),
                                color = p.text,
                                maxLines = 1,
                            )
                        }
                    }

                    Column(
                        Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(Radius.card))
                            .background(p.well)
                            .padding(horizontal = Space.xl, vertical = Space.m),
                        verticalArrangement = Arrangement.spacedBy(Space.s),
                    ) {
                        DetailRow("设备", req.name.ifBlank { "桌面端" })
                        val deviceSub = pairRequestDeviceSubtitle(req)
                        if (deviceSub.isNotEmpty()) {
                            Hairline()
                            DetailRow("系统", deviceSub)
                        }
                        Hairline()
                        DetailRow("来源", pairRequestOriginText(req))
                    }

                    if (req.origin != PairRequestOrigin.PAIR_REQUEST_ORIGIN_MACHINE) {
                        NoticeLine("只批准你面前这台电脑上的请求", NoticeKind.WARNING, filled = false)
                    }

                    Row(
                        Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(Radius.card))
                            .background(p.well)
                            .toggleable(
                                limited,
                                enabled = sending == null && doneText == null,
                                role = Role.Switch,
                                onValueChange = { limited = it },
                            )
                            .padding(horizontal = Space.xl, vertical = Space.m),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Space.m),
                    ) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Space.xxs)) {
                            Text("受限设备", style = MaterialTheme.typography.bodyLarge, color = p.text)
                            Text(
                                "能看、回答、发消息；不能新建或结束会话、接管终端（桌面端需要关掉此项才能管理电脑）",
                                style = MaterialTheme.typography.bodySmall,
                                color = p.textSecondary,
                            )
                        }
                        Switch(checked = limited, onCheckedChange = null, enabled = sending == null && doneText == null)
                    }

                    submitError?.let { err ->
                        NoticeLine(err, NoticeKind.ERROR, filled = false, onDismiss = { submitError = null })
                    }
                    doneText?.let { done ->
                        NoticeLine(done, NoticeKind.DONE, filled = false)
                    }

                    val title = req.name.ifBlank { "桌面端" }
                    FlowRow(
                        Modifier.fillMaxWidth().padding(bottom = Space.m),
                        horizontalArrangement = Arrangement.spacedBy(Space.m, if (large) Alignment.Start else Alignment.End),
                        verticalArrangement = Arrangement.spacedBy(Space.m),
                    ) {
                        Capsule(
                            label = "拒绝",
                            onClick = { submit(approve = false) },
                            emphasized = false,
                            enabled = sending == null && doneText == null,
                            busy = sending == false,
                            description = "拒绝 $title 登录",
                        )
                        Capsule(
                            label = "允许",
                            onClick = { submit(approve = true) },
                            emphasized = true,
                            enabled = sending == null && doneText == null,
                            busy = sending == true,
                            description = "允许 $title 登录",
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun DetailRow(label: String, value: String) {
    val p = palette
    Row(
        Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(Space.l),
        verticalAlignment = Alignment.Top,
    ) {
        Text(
            label,
            style = MaterialTheme.typography.bodySmall,
            color = p.textSecondary,
            modifier = Modifier.padding(top = 2.dp),
        )
        Text(
            value,
            style = MaterialTheme.typography.bodyMedium,
            color = p.text,
            modifier = Modifier.weight(1f),
        )
    }
}
