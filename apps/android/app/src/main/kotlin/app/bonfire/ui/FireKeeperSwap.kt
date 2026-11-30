package app.bonfire.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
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
import androidx.compose.ui.unit.dp
import app.bonfire.data.HubState
import app.bonfire.data.fireKeeperSwapEnvs
import app.bonfire.data.fireKeeperSwapLaunchers
import app.bonfire.net.HubError
import app.bonfire.net.HubLink
import bonfire.v1.Envelope
import bonfire.v1.FireKeeperSwapHandoff
import bonfire.v1.FireKeeperSwapPhase
import bonfire.v1.FireKeeperSwapStatus
import bonfire.v1.HostStatus
import bonfire.v1.Launcher
import bonfire.v1.ListLaunchers
import bonfire.v1.SessionSummary
import bonfire.v1.SwapFireKeeper
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

private val handoffChoices = listOf(
    FireKeeperSwapHandoff.FIRE_KEEPER_SWAP_HANDOFF_WAIT to "等这一轮结束",
    FireKeeperSwapHandoff.FIRE_KEEPER_SWAP_HANDOFF_INTERRUPT to "中断后交接",
    FireKeeperSwapHandoff.FIRE_KEEPER_SWAP_HANDOFF_SKIP to "跳过交接并结束旧会话",
)

internal fun fireKeeperAgentName(agent: String): String =
    if (agent == "claude") "Claude Code" else agentLabel(agent).ifBlank { "新 agent" }

@Composable
internal fun FireKeeperSwapNotice(status: FireKeeperSwapStatus?, pending: String?, modifier: Modifier = Modifier) {
    if (pending != null) {
        NoticeLine(pending, NoticeKind.WARNING, modifier)
        return
    }
    val phase = status?.phase ?: return
    val text = when (phase) {
        FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_WAITING -> "等这一轮结束…"
        FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_HANDOFF -> "正在交接…"
        FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_ENDING -> "正在结束旧会话…"
        FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_STARTING -> "正在启动新 agent…"
        FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_SUCCEEDED -> "已换成 ${fireKeeperAgentName(status.agent)}"
        FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_UNKNOWN -> "新 agent 可能已经启动，请查看当前状态"
        FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_FAILED -> when (status.problem) {
            "target_unavailable" -> "目标启动配置不可用，请检查目标电脑"
            "old_busy" -> "旧会话仍在工作，请等它结束或重新选择交接方式"
            "end_failed", "end_unconfirmed" -> "没确认旧会话结束，请查看当前状态"
            "start_failed" -> "没启动新 agent，请检查目标电脑"
            else -> "没换成 agent，请查看当前会话"
        }
        else -> return
    }
    Column(modifier, verticalArrangement = Arrangement.spacedBy(4.dp)) {
        NoticeLine(text, when (phase) {
            FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_SUCCEEDED -> NoticeKind.DONE
            FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_FAILED -> NoticeKind.ERROR
            FireKeeperSwapPhase.FIRE_KEEPER_SWAP_PHASE_UNKNOWN -> NoticeKind.WARNING
            else -> NoticeKind.PROGRESS
        })
        if (status.handoff_unconfirmed) {
            NoticeLine("旧 agent 的交接未确认，请查看原来的笔记。", NoticeKind.WARNING)
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun FireKeeperSwapSheet(
    hub: HubState, previous: SessionSummary, link: HubLink,
    onDismiss: () -> Unit, onSubmitted: (String) -> Unit,
) {
    val ref = previous.ref ?: return
    val envs = hub.fleet.fireKeeperSwapEnvs()
    val source = ref.machine_id to ref.env_id
    var selected by remember(source) { mutableStateOf(source) }
    val env = envs.firstOrNull { (it.machine_id to it.env_id) == selected }
    val moving = selected != source
    val scope = rememberCoroutineScope()
    var launchers by remember(selected) { mutableStateOf<List<Launcher>>(emptyList()) }
    var launcher by remember(selected) { mutableStateOf<Launcher?>(null) }
    var loading by remember(selected) { mutableStateOf(true) }
    var retry by remember(selected) { mutableStateOf(0) }
    var error by remember(selected) { mutableStateOf<String?>(null) }
    var readFailed by remember(selected) { mutableStateOf(false) }
    var sending by remember { mutableStateOf(false) }
    var choice by remember { mutableStateOf(handoffChoices.first()) }
    val working = previous.host_status == HostStatus.HOST_STATUS_WORKING ||
        previous.pending_interactions > 0 || previous.queued.isNotEmpty() || previous.compacting

    LaunchedEffect(selected, retry, env != null) {
        if (env == null) return@LaunchedEffect
        loading = true
        error = null
        readFailed = false
        try {
            val reply = link.call(Envelope(list_launchers = ListLaunchers(machine_id = env.machine_id, env_id = env.env_id)))
            launchers = fireKeeperSwapLaunchers(reply.launcher_list?.launchers.orEmpty(), previous, !moving)
            launcher = launchers.firstOrNull()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            readFailed = true
            error = "没读出启动配置，请再试"
        } finally {
            loading = false
        }
    }

    ModalBottomSheet(onDismissRequest = { if (!sending) onDismiss() }) {
        Column(
            Modifier.fillMaxWidth().heightIn(max = 560.dp).verticalScroll(rememberScrollState())
                .navigationBarsPadding().padding(horizontal = 20.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text("换 agent", style = MaterialTheme.typography.titleLarge)
            SwapMenu("电脑与环境", env?.let { "${hub.fleet.machines[it.machine_id]?.name ?: it.machine_id} · ${it.name.ifBlank { it.env_id }}" }.orEmpty(),
                envs.map { item -> item to "${hub.fleet.machines[item.machine_id]?.name ?: item.machine_id} · ${item.name.ifBlank { item.env_id }}" },
                !sending,
            ) { selected = it.machine_id to it.env_id }
            if (moving) NoticeLine("笔记留在原来的电脑或环境。", NoticeKind.WARNING)
            if (loading && env != null) {
                NoticeLine("正在读取启动配置…", NoticeKind.PROGRESS)
            } else if (env != null && launchers.isNotEmpty()) {
                SwapMenu("启动配置", launcher?.name.orEmpty(), launchers.map { it to "${fireKeeperAgentName(it.agent)} · ${it.name}" }, !sending) {
                    launcher = it
                }
            } else if (env != null && !readFailed) {
                Text("这个环境没有可换的启动配置。")
            }
            if (working) SwapMenu("交接方式", choice.second, handoffChoices.map { it to it.second }, !sending) { choice = it }
            error?.let { NoticeLine(it, NoticeKind.ERROR, onRetry = if (readFailed) ({ retry++ }) else null) }

            Row(Modifier.align(Alignment.End), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                TextButton(onClick = onDismiss, enabled = !sending) { Text("取消") }
                Button(
                    enabled = env != null && launcher != null && !loading && !sending,
                    onClick = {
                        val target = env ?: return@Button
                        val next = launcher ?: return@Button
                        sending = true
                        error = null
                        val request = SwapFireKeeper(previous = ref, machine_id = target.machine_id, env_id = target.env_id,
                            launcher = next.name, handoff = if (working) choice.first else handoffChoices.first().first)
                        scope.launch {
                            try {
                                link.call(Envelope(swap_fire_keeper = request))
                                onSubmitted("正在准备换 agent…")
                            } catch (e: CancellationException) {
                                throw e
                            } catch (e: HubError) {
                                if (e.inFlight) onSubmitted("可能已经开始换 agent，请查看当前进度")
                                else error = if (e.code == "conflict") "Fire Keeper 状态已变，请查看当前会话" else "没开始换 agent，请检查连接和运行时"
                            } finally {
                                sending = false
                            }
                        }
                    },
                ) { Text(if (sending) "正在换…" else "换") }
            }
        }
    }
}

@Composable
private fun <T> SwapMenu(label: String, value: String, choices: List<Pair<T, String>>, enabled: Boolean, onSelect: (T) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Box {
        TextButton(onClick = { open = true }, enabled = enabled && choices.isNotEmpty()) {
            Text(if (value.isEmpty()) label else "$label · $value")
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            choices.forEach { (choice, title) ->
                DropdownMenuItem(text = { Text(title) }, onClick = { open = false; onSelect(choice) })
            }
        }
    }
}
