package app.bonfire.data

import androidx.compose.runtime.mutableStateOf
import app.bonfire.BuildConfig
import app.bonfire.net.HubLink
import app.bonfire.net.LinkStatus
import bonfire.v1.Env
import bonfire.v1.EnvStatus
import bonfire.v1.HostStatus
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
import bonfire.v1.Machine
import bonfire.v1.PermissionRequest
import bonfire.v1.Question
import bonfire.v1.QuestionOption
import bonfire.v1.Questions
import bonfire.v1.SessionRef
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.TodoItem
import bonfire.v1.TodoStatus
import bonfire.v1.ToolKind
import bonfire.v1.Welcome
import kotlinx.coroutines.CoroutineScope
import okhttp3.OkHttpClient

/**
 * Debug builds only: a made-up hub to see the 现在 wall, the board and the
 * session page's gauges with every field filled, before the hubs fill them
 * (docs/protocol.md §5.6), and to take screenshots without real names
 * (CLAUDE.md). On with `adb shell am start -n app.bonfire/.MainActivity --ez demo true`,
 * off with `--ez demo false`. Its sessions' pages open on a link that never connects.
 */
object Demo {
    const val HUB = "demo"
    val on = mutableStateOf(false)
    /** Keys the user marked seen or ended here, so the board's two drags show what they do. */
    val seen = mutableStateOf(setOf<String>())
    val ended = mutableStateOf(setOf<String>())
    private var link: HubLink? = null

    fun enabled(): Boolean = BuildConfig.DEBUG && on.value

    @Synchronized
    fun link(http: OkHttpClient, scope: CoroutineScope): HubLink =
        link ?: HubLink("https://hub.example.com", "", "demo", BuildConfig.VERSION_NAME, http, scope) {}.also { link = it }

    private fun ref(machine: String, id: String) = SessionRef(machine_id = machine, env_id = "native", session_id = id)

    private fun todos(vararg t: Pair<String, TodoStatus>) = t.map { TodoItem(it.first, it.second) }

    fun states(now: Long): List<HubState> {
        val min = 60_000L
        val done = TodoStatus.TODO_STATUS_DONE
        val doing = TodoStatus.TODO_STATUS_IN_PROGRESS
        val todo = TodoStatus.TODO_STATUS_PENDING
        val sessions = listOf(
            SessionSummary(
                ref = ref("m1", "claude:tiles"), agent = "claude", title = "重构瓦片布局", workspace_name = "bonfire", cwd = "/home/me/bonfire",
                state = SessionState.SESSION_STATE_WORKING, host_status = HostStatus.HOST_STATUS_WORKING, model = "claude-opus-5-5",
                updated_at_ms = now - 1 * min, turn_started_at_ms = now - 23 * min, activity_kind = ToolKind.TOOL_KIND_EDIT,
                activity = "apps/android/app/src/main/kotlin/app/bonfire/ui/Wall.kt", activity_since_ms = now - 1 * min,
                context_tokens = 142_000, context_window = 200_000, cost_usd = 2.84, emoji = "🧱",
                todos = todos("读规格" to done, "拆出 Tile" to done, "墙的网格" to done, "看板和拖动" to doing, "会话页仪表" to todo, "截图验证" to todo),
                edited_files = 4, lines_added = 213, lines_removed = 57,
                recent = listOf("Bash make test (12 秒)", "Edit Tile.kt +38 −6", "Edit Wall.kt +12 −3"),
            ),
            SessionSummary(
                ref = ref("m1", "claude:docs"), agent = "claude", title = "协议文档 5.6 节", workspace_name = "bonfire", cwd = "/home/me/bonfire",
                state = SessionState.SESSION_STATE_UNREAD, host_status = HostStatus.HOST_STATUS_DONE, updated_at_ms = now - 8 * min,
                last_turn_ended_at_ms = now - 8 * min, context_tokens = 61_000, context_window = 200_000, emoji = "📝",
                last_text = "改好了：todos、edited_files、recent 三个字段都写进了 5.6 节，附了一张表。",
                edited_files = 1, lines_added = 13, lines_removed = 0,
                recent = listOf("Read docs/protocol.md", "Edit docs/protocol.md +13 −0", "改好了：三个字段都写进了 5.6 节"),
            ),
            SessionSummary(
                ref = ref("m2", "codex:migrate"), agent = "codex", title = "退款对账迁移", workspace_name = "payments-api", cwd = "/home/me/payments-api",
                state = SessionState.SESSION_STATE_NEEDS_YOU, host_status = HostStatus.HOST_STATUS_BLOCKED, updated_at_ms = now - 2 * min,
                pending_interactions = 1, context_tokens = 88_000, context_window = 272_000, emoji = "🗄️",
                todos = todos("写迁移脚本" to done, "测试库上跑一遍" to doing, "核对金额" to todo),
                edited_files = 2, lines_added = 96, lines_removed = 4,
            ),
            SessionSummary(
                ref = ref("m1", "claude:question"), agent = "claude", title = "看板瓦片的协议字段", workspace_name = "bonfire", cwd = "/home/me/bonfire",
                state = SessionState.SESSION_STATE_NEEDS_YOU, host_status = HostStatus.HOST_STATUS_BLOCKED, updated_at_ms = now - 4 * min,
                pending_interactions = 1, emoji = "🧩",
            ),
            SessionSummary(
                ref = ref("m2", "codex:ci"), agent = "codex", title = "CI 偶发失败", workspace_name = "payments-api", cwd = "/home/me/payments-api",
                state = SessionState.SESSION_STATE_WORKING, host_status = HostStatus.HOST_STATUS_WORKING, updated_at_ms = now,
                turn_started_at_ms = now - 6 * min, activity_kind = ToolKind.TOOL_KIND_RUN, activity = "go test ./... -run TestRefund -count 20",
                activity_since_ms = now - 2 * min, context_tokens = 240_000, context_window = 272_000, emoji = "🔁",
                recent = listOf("Read internal/refund/ledger_test.go", "Bash go test ./internal/refund"),
            ),
            SessionSummary(
                ref = ref("m1", "pi:watch"), agent = "pi", title = "每小时检查构建", workspace_name = "game-client", cwd = "/home/me/game-client",
                state = SessionState.SESSION_STATE_IDLE, host_status = HostStatus.HOST_STATUS_IDLE, waiting = true, updated_at_ms = now - 30 * min,
                emoji = "⏰", last_text = "下次 15:00 再看一遍。",
            ),
            SessionSummary(
                ref = ref("m1", "claude:blog"), agent = "claude", title = "写 Go 1.27 迭代器的介绍", workspace_name = "blog", cwd = "/home/me/blog",
                state = SessionState.SESSION_STATE_IDLE, host_status = HostStatus.HOST_STATUS_IDLE, updated_at_ms = now - 50 * min,
                last_turn_ended_at_ms = now - 50 * min, emoji = "✍️",
            ),
            SessionSummary(
                ref = ref("m2", "claude:long"), agent = "claude",
                title = "A very long English session title that will not fit on one line of the tile at all",
                workspace_name = "payments-api", cwd = "/home/me/payments-api", state = SessionState.SESSION_STATE_IDLE,
                host_status = HostStatus.HOST_STATUS_IDLE, updated_at_ms = now - 90 * min, last_turn_ended_at_ms = now - 90 * min, emoji = "📚",
            ),
            SessionSummary(
                ref = ref("m1", "claude:old"), agent = "claude", title = "一个很长很长的中文会话标题，用来看瓦片上放不下的时候怎么截断",
                workspace_name = "bonfire", cwd = "/home/me/bonfire", state = SessionState.SESSION_STATE_OFFLINE,
                host_status = HostStatus.HOST_STATUS_NOT_RUNNING, updated_at_ms = now - 3 * 60 * min, emoji = "🧹",
            ),
        )
        val interactions = listOf(
            Interaction(
                id = "ix1", session = ref("m1", "claude:question"), state = InteractionState.INTERACTION_STATE_PENDING, created_at_ms = now - 4 * min,
                question = Questions(
                    questions = listOf(
                        Question(
                            question = "瓦片上的实时预览要几行？",
                            options = listOf(QuestionOption("3 行"), QuestionOption("只要当前动作"), QuestionOption("5 行")),
                        ),
                    ),
                ),
            ),
            Interaction(
                id = "ix2", session = ref("m2", "codex:migrate"), state = InteractionState.INTERACTION_STATE_PENDING, created_at_ms = now - 2 * min,
                permission = PermissionRequest(tool_name = "Bash", summary = "make migrate DB=test", input = "make migrate DB=test"),
            ),
        )
        val machines = listOf(Machine(machine_id = "m1", name = "my-mac", online = true), Machine(machine_id = "m2", name = "dev-box", online = true))
        val envs = machines.map { Env(machine_id = it.machine_id, env_id = "native", status = EnvStatus.ENV_STATUS_ONLINE) }
        val fleet = Fleet(
            rev = 1,
            machines = machines.associateBy { it.machine_id },
            envs = envs.associateBy { it.machine_id + "/" + it.env_id },
            sessions = sessions.map {
                when (it.ref.key()) {
                    in ended.value -> it.copy(state = SessionState.SESSION_STATE_IDLE, host_status = HostStatus.HOST_STATUS_NOT_RUNNING, updated_at_ms = now)
                    in seen.value -> if (it.state == SessionState.SESSION_STATE_UNREAD) it.copy(state = SessionState.SESSION_STATE_IDLE) else it
                    else -> it
                }
            }.associateBy { it.ref.key() },
            interactions = interactions.associateBy { it.id },
        )
        val account = HubAccount("https://hub.example.com", HUB, "Firelink", "demo", "owner", "")
        return listOf(HubState(account, LinkStatus.Online(Welcome()), fleet, now))
    }
}
