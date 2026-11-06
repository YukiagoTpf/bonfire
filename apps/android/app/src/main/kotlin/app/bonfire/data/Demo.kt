package app.bonfire.data

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import androidx.compose.runtime.mutableStateOf
import app.bonfire.BuildConfig
import app.bonfire.net.HubLink
import app.bonfire.net.LinkStatus
import bonfire.v1.AgentSetup
import bonfire.v1.Attachment
import bonfire.v1.Attention
import bonfire.v1.Board
import bonfire.v1.BoardColumn
import bonfire.v1.Brief
import bonfire.v1.BriefKind
import bonfire.v1.BriefSource
import bonfire.v1.Env
import bonfire.v1.EnvStatus
import bonfire.v1.Escalation
import bonfire.v1.HostStatus
import bonfire.v1.Interaction
import bonfire.v1.InteractionState
import bonfire.v1.Invite
import bonfire.v1.InviteKind
import bonfire.v1.Machine
import bonfire.v1.PermissionRequest
import bonfire.v1.Question
import bonfire.v1.QuestionOption
import bonfire.v1.Questions
import bonfire.v1.SessionRef
import bonfire.v1.SessionRole
import bonfire.v1.SessionState
import bonfire.v1.SessionSummary
import bonfire.v1.SetupCheck
import bonfire.v1.Step
import bonfire.v1.StepKind
import bonfire.v1.TeamCounts
import bonfire.v1.ToolKind
import bonfire.v1.ToolTally
import bonfire.v1.Turn
import bonfire.v1.TurnState
import bonfire.v1.Welcome
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import okhttp3.Interceptor
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import java.io.ByteArrayOutputStream

/**
 * Debug builds only: a made-up hub with keepers, leaders, workers and solo
 * sessions in every attention (docs/layout.md §11), with briefs and turn
 * digests, before the hubs fill them (docs/protocol.md §5.7), and to take
 * screenshots without real names (CLAUDE.md). On with
 * `adb shell am start -n app.bonfire/.MainActivity --ez demo true`, off with
 * `--ez demo false`; `--ez demo_old true` shows it as a hub that knows
 * nothing of teams and briefs. Its session pages show made-up turns; what
 * the user does to it (seen, muted, archived, ended, taken over, a team
 * stopped, a word to a keeper) changes its sessions here.
 *
 * It also has a plugin environment "plaza" with a board (four columns, a
 * hundred cards in five groups, docs/protocol.md §11.11), setup checks on
 * its computers (§5.8), and makes made-up invites (§9.7).
 * `--ez demo_unpaired true` shows the app before any Firelink;
 * `--ez demo_nocomputer true` a Firelink without computers, where one
 * joins a few seconds after a computer invite.
 * `--ez demo_two true` pairs a second Firelink, "work", whose computer is
 * also called my-mac and has a bonfire with its own keeper; bonfire then
 * runs on dev-box too, without one (跟 Keeper 说's places, docs/layout.md §11.2).
 */
object Demo {
    const val HUB = "demo"
    /** The second Firelink of `demo_two`. */
    const val WORK_HUB = "demo-work"
    val on = mutableStateOf(false)
    /** As a hub before teams and briefs: the new fields left empty. */
    val old = mutableStateOf(false)
    val seen = mutableStateOf(setOf<String>())
    val ended = mutableStateOf(setOf<String>())
    val muted = mutableStateOf(setOf<String>())
    val archived = mutableStateOf(setOf<String>())
    val taken = mutableStateOf(setOf<String>())
    /** Words said to a project's keeper, by project. */
    val told = mutableStateOf(mapOf<String, String>())
    /** Before any Firelink: no hubs at all. */
    val unpaired = mutableStateOf(false)
    /** A Firelink without computers, until one joins on an invite. */
    val noComputer = mutableStateOf(false)
    val joined = mutableStateOf(false)
    /** A second Firelink with a same-named project. */
    val two = mutableStateOf(false)
    /** Cards moved on the board: key → column. */
    val moves = mutableStateOf(mapOf<String, String>())
    private var link: HubLink? = null

    fun enabled(): Boolean = BuildConfig.DEBUG && on.value

    @Synchronized
    fun link(http: OkHttpClient, scope: CoroutineScope): HubLink =
        link ?: HubLink("https://hub.example.com", "", "demo", BuildConfig.VERSION_NAME, http.newBuilder().addInterceptor(::blob).build(), scope) {}
            .also { link = it }

    /** The files questions come with here, and the session whose machine has each. */
    private val JP_PNG = Attachment(blob_id = "demo-jp-layout", name = "jp-layout.png", mime = "image/png", width = 640, height = 400)
    private val HK_PNG = Attachment(blob_id = "demo-hk-sample", name = "hk-sample.png", mime = "image/png", width = 400, height = 400)
    private val REPORT_HTML = "<!doctype html><meta charset=utf-8><title>解析报告</title><h1>日股题型解析</h1>" +
        "<p>22 个用例全过；港股的 3 种格式还没覆盖。</p><table><tr><th>格式</th><th>用例</th></tr><tr><td>JP-A</td><td>12</td></tr>" +
        "<tr><td>JP-B</td><td>10</td></tr></table>"
    private val REPORT = Attachment(blob_id = "demo-parser-report", name = "parser-report.html", mime = "text/html", size = REPORT_HTML.toByteArray().size.toLong())
    private val blobs = mapOf(JP_PNG.blob_id to (ref("m1", "l-22") to JP_PNG), REPORT.blob_id to (ref("m1", "l-22") to REPORT), HK_PNG.blob_id to (ref("m1", "l-24") to HK_PNG))

    /** GET /v1/blobs/{id}?session=…: made up here; one asked of the wrong session is not there, as on a hub. */
    private fun blob(chain: Interceptor.Chain): Response {
        val req = chain.request()
        val path = req.url.encodedPath
        if (!path.startsWith("/v1/blobs/")) return chain.proceed(req)
        val (from, a) = blobs[path.removePrefix("/v1/blobs/")] ?: return notFound(req)
        if (req.url.queryParameter("session") != from.key()) return notFound(req)
        val bytes = if (a == REPORT) REPORT_HTML.toByteArray() else picture(a)
        return Response.Builder().request(req).protocol(Protocol.HTTP_1_1).code(200).message("OK")
            .body(bytes.toResponseBody(a.mime.toMediaType())).build()
    }

    private fun notFound(req: Request) = Response.Builder().request(req).protocol(Protocol.HTTP_1_1).code(404).message("Not Found")
        .body("{\"error\":\"no such blob\"}".toResponseBody("application/json".toMediaType())).build()

    /** A screenshot-like picture: a header and rows of a table, in the demo's own colours. */
    private fun picture(a: Attachment): ByteArray {
        val bmp = Bitmap.createBitmap(a.width, a.height, Bitmap.Config.ARGB_8888)
        val c = Canvas(bmp)
        val paint = Paint(Paint.ANTI_ALIAS_FLAG)
        c.drawColor(if (a == JP_PNG) 0xFFF4EFE8.toInt() else 0xFFE8EFF4.toInt())
        paint.color = if (a == JP_PNG) 0xFFE07B39.toInt() else 0xFF3A7BD5.toInt()
        c.drawRect(0f, 0f, a.width.toFloat(), a.height * 0.18f, paint)
        paint.color = 0xFFFFFFFF.toInt()
        paint.textSize = a.height * 0.08f
        c.drawText(if (a == JP_PNG) "JP 题型 · 版式" else "HK 样例", a.width * 0.05f, a.height * 0.12f, paint)
        for (i in 0 until 5) {
            val top = a.height * (0.26f + i * 0.14f)
            paint.color = if (i % 2 == 0) 0xFFFFFFFF.toInt() else 0xFFEDE6DE.toInt()
            c.drawRect(a.width * 0.05f, top, a.width * 0.95f, top + a.height * 0.11f, paint)
            paint.color = 0xFF8A817A.toInt()
            c.drawRect(a.width * 0.08f, top + a.height * 0.04f, a.width * (0.3f + 0.1f * i), top + a.height * 0.07f, paint)
        }
        return ByteArrayOutputStream().also { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }.toByteArray()
    }

    private fun ref(machine: String, id: String) = SessionRef(machine_id = machine, env_id = "native", session_id = id)
    private const val MIN = 60_000L

    private fun brief(goal: String, now: String, ask: String = "", outcome: String = "", kind: BriefKind = BriefKind.BRIEF_KIND_DEV) =
        Brief(goal = goal, now = now, ask = ask, outcome = outcome, kind = kind, source = BriefSource.BRIEF_SOURCE_DIGEST)

    private fun session(
        id: String, project: String, title: String, now: Long, ago: Long, emoji: String,
        state: SessionState = SessionState.SESSION_STATE_IDLE, attention: Attention = Attention.ATTENTION_QUIET,
        role: SessionRole = SessionRole.SESSION_ROLE_UNSPECIFIED, parent: String? = null, team: TeamCounts? = null,
        brief: Brief? = null, agent: String = "claude", machine: String = "m1", lastText: String = "",
        escalation: Escalation? = null, doneAgo: Long = 0, pending: Int = 0, model: String = "claude-opus-5-5",
        // Waiting in its queue, and which of those the team sent (docs/protocol.md §11.12).
        queued: List<String> = emptyList(), teamQueued: List<Int> = emptyList(),
    ) = SessionSummary(
        ref = ref(machine, id), agent = agent, title = title, workspace_name = project, cwd = "/home/me/$project",
        state = state, host_status = when (state) {
            SessionState.SESSION_STATE_WORKING -> HostStatus.HOST_STATUS_WORKING
            SessionState.SESSION_STATE_NEEDS_YOU -> HostStatus.HOST_STATUS_BLOCKED
            SessionState.SESSION_STATE_UNREAD -> HostStatus.HOST_STATUS_DONE
            else -> HostStatus.HOST_STATUS_IDLE
        },
        updated_at_ms = now - ago * MIN, turn_started_at_ms = if (state == SessionState.SESSION_STATE_WORKING) now - ago * MIN else 0,
        last_turn_ended_at_ms = if (state != SessionState.SESSION_STATE_WORKING) now - ago * MIN else 0,
        emoji = emoji, model = model, role = role, parent = parent?.let { ref(machine, it) }, team = team, brief = brief,
        attention = attention, last_text = lastText, escalation = escalation, pending_interactions = pending,
        done_at_ms = if (doneAgo > 0) now - doneAgo * MIN else 0, seen_at_ms = now - 150 * MIN, context_tokens = 76_000, context_window = 200_000,
        queued = queued, team_queued = teamQueued,
        // The team's sessions start in bypass (docs/architecture.md §5.8): the permission menu lists it, ticked.
        permission_mode = if (role == SessionRole.SESSION_ROLE_UNSPECIFIED) "" else "bypassPermissions",
    )

    private val W = SessionState.SESSION_STATE_WORKING
    private val N = SessionState.SESSION_STATE_NEEDS_YOU
    private val U = SessionState.SESSION_STATE_UNREAD
    private val KEEPER = SessionRole.SESSION_ROLE_KEEPER
    private val LEADER = SessionRole.SESSION_ROLE_LEADER
    private val WORKER = SessionRole.SESSION_ROLE_WORKER
    private val WAIT = Attention.ATTENTION_WAITING_ON_YOU
    private val RUN = Attention.ATTENTION_RUNNING
    private val TEAM = Attention.ATTENTION_TEAM

    fun sessions(now: Long): List<SessionSummary> = listOf(
        // 题库插件: a keeper, four leaders at it (one waits on you), one done.
        // It passes #24's question on, with the picture #24 shared.
        session("k-quiz", "题库插件", "题库插件 Keeper", now, 5, "", attention = WAIT, role = KEEPER,
            team = TeamCounts(leaders = 4, leaders_working = 3), brief = brief("看着题库插件", "#22 要你定一题，#24 照着做"),
            lastText = "#22 要你定一题，#24 照着做。",
            escalation = Escalation(text = "#24 的港股样例和 #22 的版式不一样，要不要等 #22 定了再动？", from = ref("m1", "l-24"),
                at_ms = now - 3 * MIN, attachments = listOf(HK_PNG), files_from = ref("m1", "l-24")),
            queued = listOf("先看 #22 的", "Leader「#23 题库去重」：两种去重办法比完了，选按题干哈希", "#24 也一起看"), teamQueued = listOf(1)),
        session("l-22", "题库插件", "#22 日股题型", now, 4, "🧩", N, WAIT, LEADER, "k-quiz",
            TeamCounts(workers = 4, working = 1, idle = 2, failed = 1),
            brief("#22 日股题型", "解析器写到一半，文档等 Leader 审", ask = "要不要连港股一起支持？"),
            escalation = Escalation(text = "要不要连港股一起支持？", from = ref("m1", "w-22-compat"), interaction_id = "ix-compat", at_ms = now - 10 * MIN,
                attachments = listOf(JP_PNG, REPORT)),
            queued = listOf("Worker「写文档」做完：README 补了日股一节", "Worker「解析器」问：假名题干要不要转成罗马字？"), teamQueued = listOf(0, 1)),
        session("l-23", "题库插件", "#23 题库去重", now, 25, "🧹", W, RUN, LEADER, "k-quiz", TeamCounts(workers = 2, working = 2),
            brief("#23 题库去重", "读完 issue，在比对两种去重办法")),
        session("l-24", "题库插件", "#24 港股题型", now, 8, "🀄", W, RUN, LEADER, "k-quiz", TeamCounts(workers = 2, working = 1, idle = 1),
            brief("#24 港股题型", "照 #22 的解析器抄一份，先写测试")),
        session("l-25", "题库插件", "#25 错题本导出", now, 50, "📤", W, RUN, LEADER, "k-quiz", TeamCounts(workers = 1, working = 1),
            brief("#25 错题本导出", "CSV 做完，在做 PDF 版式")),
        session("l-21", "题库插件", "#21 难度标签", now, 180, "🏷️", attention = Attention.ATTENTION_ARCHIVED, role = LEADER, parent = "k-quiz",
            brief = brief("#21 难度标签", "", outcome = "合进 main，发了 0.10.1"), doneAgo = 170),
        // #22's workers.
        session("w-22-parser", "题库插件", "写解析器", now, 1, "", W, TEAM, WORKER, "l-22", brief = brief("写解析器", "parser/jp.go 写到第 3 种题")),
        session("w-22-tests", "题库插件", "写测试", now, 30, "", attention = TEAM, role = WORKER, parent = "l-22", agent = "codex",
            brief = brief("写测试", "22 个用例，全过", kind = BriefKind.BRIEF_KIND_TEST), model = "gpt-5.5"),
        session("w-22-docs", "题库插件", "改文档", now, 12, "", attention = TEAM, role = WORKER, parent = "l-22",
            brief = brief("改文档", "README 和题型说明改完，等 Leader 审")),
        session("w-22-compat", "题库插件", "查兼容", now, 12, "", N, TEAM, WORKER, "l-22", agent = "codex", pending = 1,
            brief = brief("查兼容", "CI 镜像缺 tzdata，Leader 让它重跑", kind = BriefKind.BRIEF_KIND_DEBUG), model = "gpt-5.5"),
        // 网关: a keeper waiting on you through a leader's permission card.
        session("k-gw", "网关", "网关 Keeper", now, 2, "", role = KEEPER, machine = "m2",
            team = TeamCounts(leaders = 2, leaders_working = 1), brief = brief("看着网关", "换证书要你点允许")),
        session("l-cert", "网关", "网关换新证书", now, 1, "🔐", N, WAIT, LEADER, "k-gw", TeamCounts(workers = 1, working = 0, waiting = 1),
            brief("网关换新证书", "新证书签好了，要重启网关", kind = BriefKind.BRIEF_KIND_OPS), machine = "m2", pending = 1),
        session("l-rate", "网关", "限流令牌桶", now, 35, "🚦", W, RUN, LEADER, "k-gw", TeamCounts(workers = 2, working = 2),
            brief("限流令牌桶", "压测跑到第二轮，P99 还在看"), machine = "m2"),
        // bonfire: a keeper with nothing at hand.
        session("k-bf", "bonfire", "bonfire Keeper", now, 90, "", role = KEEPER, team = TeamCounts(),
            brief = brief("看着 bonfire", "#31 拆好了，等你排期")),
        // On their own.
        session("s-refund", "payments-api", "退款对账迁移", now, 2, "🗄️", N, WAIT, machine = "m2", agent = "codex", pending = 1,
            brief = brief("退款对账迁移", "迁移脚本写完，要在测试库上跑"), model = "gpt-5.5"),
        // The session page's things and conversations (docs/layout.md §11.3): see csvTurns.
        session("s-csv", "tidepool", "导出页 CSV 优化", now, 3, "🧾", N, WAIT, pending = 1,
            brief = brief("导出 CSV 提速并加分页", "rc1 已打好，CI 通过", ask = "推到 main 吗？")).copy(seen_at_ms = now - 90 * MIN),
        session("s-docs", "bonfire", "协议文档 5.6 节", now, 8, "📝", U, Attention.ATTENTION_NEW,
            brief = brief("协议文档 5.6 节", "三个字段都写进了 5.6 节，附了一张表"),
            lastText = "改好了：todos、edited_files、recent 三个字段都写进了 5.6 节。"),
        session("s-ci", "payments-api", "CI 偶发失败", now, 6, "🔁", W, RUN, machine = "m2", agent = "codex",
            brief = brief("CI 偶发失败", "跑 20 遍 TestRefund，看哪次挂", kind = BriefKind.BRIEF_KIND_DEBUG), model = "gpt-5.5"),
        session("s-watch", "game-client", "每小时检查构建", now, 30, "⏰", agent = "pi", lastText = "下次 15:00 再看一遍。", model = "deepseek-v4-pro"),
        session("s-blog", "blog", "写 Go 1.27 迭代器的介绍", now, 50, "✍️", brief = brief("Go 1.27 迭代器介绍", "初稿写完，等你看", kind = BriefKind.BRIEF_KIND_RESEARCH)),
        session("s-long", "payments-api", "A very long English session title that will not fit on one line of the card at all", now, 90, "📚", machine = "m2"),
        session("s-longzh", "bonfire", "一个很长很长的中文会话标题，用来看简报卡上放不下的时候怎么截断", now, 180, "🧶"),
        session("s-chat", "blog", "随便聊聊", now, 300, "💬", attention = Attention.ATTENTION_ARCHIVED,
            brief = brief("闲聊", "", kind = BriefKind.BRIEF_KIND_CHAT)).copy(archived_at_ms = now - 200 * MIN),
    ) + if (!two.value) emptyList() else listOf(
        // bonfire on a second computer of this Firelink, without a keeper.
        session("s-bf-box", "bonfire", "在 dev-box 上跑集成测试", now, 4, "🧪", machine = "m2", brief = brief("集成测试", "跑到第 3 组")),
    )

    /** The sessions of `demo_two`'s Firelink: a bonfire of its own, keeper and all. */
    fun workSessions(now: Long): List<SessionSummary> = listOf(
        session("k-bf-w", "bonfire", "bonfire Keeper", now, 20, "", role = KEEPER, team = TeamCounts(), machine = "w1",
            brief = brief("看着 work 上的 bonfire", "等你说下一件")),
        session("s-bf-w", "bonfire", "修 CI 缓存", now, 1, "🧰", W, RUN, machine = "w1", brief = brief("修 CI 缓存", "换了缓存键，在重跑")),
    )

    fun states(now: Long): List<HubState> {
        if (unpaired.value) return emptyList()
        if (noComputer.value) return listOf(bare(now))
        val interactions = listOf(
            // #22's worker asked its leader; the leader passed it up.
            Interaction(
                id = "ix-compat", session = ref("m1", "w-22-compat"), state = InteractionState.INTERACTION_STATE_PENDING, created_at_ms = now - 12 * MIN,
                handled_by = ref("m1", "l-22"),
                question = Questions(listOf(Question(question = "两边代码格式不同，要不要连港股一起支持？",
                    options = listOf(QuestionOption("只做日股，港股另开一件"), QuestionOption("日股、港股一起做"))))),
            ),
            Interaction(
                id = "ix-cert", session = ref("m2", "l-cert"), state = InteractionState.INTERACTION_STATE_PENDING, created_at_ms = now - 1 * MIN,
                permission = PermissionRequest(tool_name = "Bash", summary = "systemctl restart gateway", input = "systemctl restart gateway"),
            ),
            Interaction(
                id = "ix-csv", session = ref("m1", "s-csv"), state = InteractionState.INTERACTION_STATE_PENDING, created_at_ms = now - 2 * MIN,
                question = Questions(listOf(Question(question = "推到 main 吗？",
                    options = listOf(QuestionOption("推到 main"), QuestionOption("先别推，我再看看"))))),
            ),
            Interaction(
                id = "ix-refund", session = ref("m2", "s-refund"), state = InteractionState.INTERACTION_STATE_PENDING, created_at_ms = now - 2 * MIN,
                permission = PermissionRequest(tool_name = "Bash", summary = "make migrate DB=test", input = "make migrate DB=test"),
            ),
        )
        val machines = listOf(
            Machine(machine_id = "m1", name = "my-mac", online = true, os = "darwin"),
            Machine(machine_id = "m2", name = "dev-box", online = true, os = "linux"),
        )
        val envs = machines.map {
            Env(machine_id = it.machine_id, env_id = "native", status = EnvStatus.ENV_STATUS_ONLINE, setup = (if (it.machine_id == "m1") READY else UNREADY).copy(checked_at_ms = now - 20 * MIN))
        } + Env(
            machine_id = "m1", env_id = "plugin:plaza", name = "plaza", host_kind = "plugin", status = EnvStatus.ENV_STATUS_ONLINE,
            caps = listOf("send", "interrupt", BOARD_CAP), board = Board(COLUMNS),
        )
        val old = old.value
        val sessions = sessions(now).let { list ->
            // An older hub: no teams, no briefs, no attention; the keepers and workers come as plain sessions.
            if (old) list.map {
                it.copy(role = SessionRole.SESSION_ROLE_UNSPECIFIED, parent = null, team = null, brief = null,
                    attention = Attention.ATTENTION_UNSPECIFIED, escalation = null, done_at_ms = 0, archived_at_ms = 0)
            } else list
        }.map { s -> edited(s, now) } + boardSessions(now).map { s -> edited(s, now) }
        val fleet = Fleet(
            rev = 1,
            machines = machines.associateBy { it.machine_id },
            envs = envs.associateBy { it.machine_id + "/" + it.env_id },
            sessions = sessions.associateBy { it.ref.key() },
            interactions = interactions.filter { ix -> sessions.any { it.ref.key() == ix.session.key() && it.host_status != HostStatus.HOST_STATUS_NOT_RUNNING } }
                .map { if (old) it.copy(handled_by = null) else it }.associateBy { it.id },
        )
        val account = HubAccount("https://hub.example.com", HUB, "Firelink", "demo", "owner", "")
        val caps = if (old) emptyList() else listOf(BRIEFS_CAP, TEAMS_CAP, "titles", "avatars", INVITES_CAP)
        val first = HubState(account, LinkStatus.Online(Welcome(capabilities = caps)), fleet, now)
        return if (two.value) listOf(first, work(now, caps)) else listOf(first)
    }

    /** `demo_two`'s second Firelink: its computer has the same name as the first one's. */
    private fun work(now: Long, caps: List<String>): HubState {
        val machines = listOf(Machine(machine_id = "w1", name = "my-mac", online = true, os = "darwin"))
        val envs = machines.map { Env(machine_id = it.machine_id, env_id = "native", status = EnvStatus.ENV_STATUS_ONLINE, setup = READY.copy(checked_at_ms = now)) }
        val sessions = workSessions(now).map { s -> edited(s, now) }
        val fleet = Fleet(
            rev = 1, machines = machines.associateBy { it.machine_id }, envs = envs.associateBy { it.machine_id + "/" + it.env_id },
            sessions = sessions.associateBy { it.ref.key() },
        )
        val account = HubAccount("https://work.example.com", WORK_HUB, "work", "demo", "owner", "")
        return HubState(account, LinkStatus.Online(Welcome(capabilities = caps)), fleet, now)
    }

    /** What the user did to it here. */
    private fun edited(s: SessionSummary, now: Long): SessionSummary {
        val k = s.ref.key()
        var o = s
        if (k in ended.value) o = o.copy(state = SessionState.SESSION_STATE_IDLE, host_status = HostStatus.HOST_STATUS_NOT_RUNNING, updated_at_ms = now,
            attention = if (o.attention == Attention.ATTENTION_UNSPECIFIED) o.attention else Attention.ATTENTION_ARCHIVED,
            done_at_ms = if (o.role == SessionRole.SESSION_ROLE_LEADER) now else o.done_at_ms)
        if (k in seen.value && o.state == SessionState.SESSION_STATE_UNREAD) o = o.copy(state = SessionState.SESSION_STATE_IDLE,
            attention = if (o.attention == Attention.ATTENTION_NEW) Attention.ATTENTION_QUIET else o.attention)
        if (k in muted.value) o = o.copy(muted = true, attention = if (o.attention == WAIT || o.attention == Attention.ATTENTION_UNSPECIFIED) o.attention else Attention.ATTENTION_QUIET)
        if (k in archived.value) o = o.copy(archived_at_ms = now, attention = if (o.attention == Attention.ATTENTION_UNSPECIFIED) o.attention else Attention.ATTENTION_ARCHIVED)
        if (k in taken.value) o = o.copy(taken_over = true, attention = if (o.attention == TEAM) Attention.ATTENTION_RUNNING else o.attention)
        moves.value[k]?.let { o = o.copy(board_column = it, updated_at_ms = now) }
        return o
    }

    /** herdr and Claude, Codex ready; Pi not installed. */
    private val READY = SetupCheck(
        herdr_version = "0.9.5", herdr_ok = true, checked_at_ms = 1,
        agents = listOf(AgentSetup("claude", true, "2.1.308", true), AgentSetup("codex", true, "0.166.0", true), AgentSetup("pi", false)),
    )

    /** herdr not running, Codex's hooks not in: 2 项没就绪. */
    private val UNREADY = SetupCheck(
        herdr_version = "0.9.5", herdr_ok = false, checked_at_ms = 1,
        agents = listOf(AgentSetup("claude", true, "2.1.308", true), AgentSetup("codex", true, "0.166.0", false), AgentSetup("pi", false)),
        notes = listOf("herdr: 0.9.5, not running: start herdr in a terminal; agents run inside it", "codex: herdr hooks outdated: herdr integration install codex"),
    )

    private val COLUMNS = listOf(
        BoardColumn(id = "todo", name = "待处理", droppable = true),
        BoardColumn(id = "doing", name = "进行中"),
        BoardColumn(id = "review", name = "待审", droppable = true),
        BoardColumn(id = "done", name = "完成", droppable = true, confirm = true, terminal = true),
    )
    private val GROUPS = listOf("支付", "搜索", "增长", "客服", "基础设施")
    private val TASKS = listOf(
        "退款回调超时重试", "调低慢查询告警阈值", "整理客服话术库", "补齐缺失埋点", "依赖升级", "对账任务提速", "风控阈值调优", "订单超时关单",
        "支付渠道切换", "搜索结果去重", "新用户引导页改版", "工单自动分配", "日志采样率调低", "缓存穿透防护", "导出 CSV 乱码", "短信模板审核",
        "图片 CDN 迁移", "数据库连接池", "接口限流", "权限审计日志", "账单导出", "搜索联想词",
    )

    /** plaza's cards: 12 to do, 30 in progress, 4 for review, the rest done; two for review and one in progress wait on you. */
    private fun boardSessions(now: Long): List<SessionSummary> = (0 until 100).map { i ->
        val column = when {
            i < 12 -> "todo"
            i < 42 -> "doing"
            i < 46 -> "review"
            else -> "done"
        }
        val waits = i == 42 || i == 43 || i == 12
        val working = column == "doing" && i % 3 == 0 && !waits
        val task = TASKS[i % TASKS.size]
        val title = if (i < TASKS.size) task else "$task #${i / TASKS.size + 1}"
        session(
            "c-$i", "plaza", title, now, (i * 37L) % 600 + 3, "",
            state = when {
                waits -> N
                working -> W
                else -> SessionState.SESSION_STATE_IDLE
            },
            attention = when {
                waits -> WAIT
                working -> RUN
                else -> Attention.ATTENTION_QUIET
            },
            brief = when {
                i == 42 -> brief(title, "改了 3 个文件，测试都过了", ask = "合到 main？")
                i == 43 -> brief(title, "", ask = "两种做法，选哪个？")
                i == 12 -> brief(title, "第 3/5 步：改阈值", ask = "要动线上配置，允许吗？")
                i % 4 == 1 -> brief(title, "第 ${i % 5 + 1}/5 步：${if (working) "写测试" else "等 CI"}")
                else -> null
            },
            agent = "plaza", model = "",
        ).copy(
            ref = SessionRef(machine_id = "m1", env_id = "plugin:plaza", session_id = "c-$i"), board_column = column, group = GROUPS[i % GROUPS.size],
            cwd = "", context_tokens = 0, context_window = 0,
        )
    }

    /** As a hub moving a card: a moment later, or why not; c-8 never answers. */
    suspend fun move(key: String, column: String): String? {
        delay(500)
        if (key.endsWith("/c-8")) return "插件没应答，等一会儿再试"
        if (COLUMNS.none { it.id == column && it.droppable }) return "这一列不能放"
        moves.value += key to column
        return null
    }

    /** A Firelink with no computers yet; one joins once a computer invite was made. */
    private fun bare(now: Long): HubState {
        val machines = if (joined.value) listOf(Machine(machine_id = "m9", name = "new-pc", online = true, os = "linux")) else emptyList()
        val envs = machines.map { Env(machine_id = it.machine_id, env_id = "native", status = EnvStatus.ENV_STATUS_ONLINE, setup = UNREADY.copy(checked_at_ms = now)) }
        val fleet = Fleet(rev = 1, machines = machines.associateBy { it.machine_id }, envs = envs.associateBy { it.machine_id + "/" + it.env_id })
        val account = HubAccount("https://hub.example.com", HUB, "Firelink", "demo", "owner", "")
        return HubState(account, LinkStatus.Online(Welcome(capabilities = listOf(BRIEFS_CAP, TEAMS_CAP, INVITES_CAP))), fleet, now)
    }

    /** A made-up invite; for a computer on the bare Firelink, one joins 6 seconds later. */
    fun invite(kind: InviteKind, name: String, scope: CoroutineScope): Invite {
        val code = "DEMO-" + (1000..9999).random()
        val expires = System.currentTimeMillis() + 10 * MIN
        if (kind == InviteKind.INVITE_KIND_MACHINE && noComputer.value) scope.launch { delay(6_000); joined.value = true }
        return if (kind == InviteKind.INVITE_KIND_MACHINE) Invite(
            code = code, expires_at_ms = expires,
            install_sh = "curl -fsSL https://hub.example.com:8443/v1/install/$code | sh",
            install_ps1 = "[Net.ServicePointManager]::SecurityProtocol='Tls12'; iex ((New-Object Net.WebClient).DownloadString('https://hub.example.com:8443/v1/install/$code.ps1'))",
            cli = "bonfire kindle https://hub.example.com:8443 $code",
        ) else Invite(
            code = code, expires_at_ms = expires,
            link = "bonfire://kindle?hub=https%3A%2F%2Fhub.example.com%3A8443&code=$code",
            cli = "bonfire kindle -device https://hub.example.com:8443 $code",
        )
    }

    /** A team stopped: the leader and its workers end. */
    fun stopTeam(leaderKey: String) {
        val now = System.currentTimeMillis()
        ended.value += sessions(now).filter { it.ref.key() == leaderKey || it.parent?.key() == leaderKey }.map { it.ref.key() }
    }

    /**
     * A message sent on a made-up session's page: the turn it starts, running, and
     * the same turn ended a few seconds on. The user's reply is a new thing; the one
     * before it should stay open (docs/layout.md §11.3).
     */
    fun reply(text: String, n: Int): Pair<Turn, Turn> {
        val now = System.currentTimeMillis()
        val running = Turn(
            turn_id = "reply-$n", prompt = text, state = TurnState.TURN_STATE_RUNNING, started_at_ms = now,
            activity_kind = ToolKind.TOOL_KIND_RUN, activity = "git push origin main", seq_from = 1_000L + n * 10, seq_to = 1_000L + n * 10,
        )
        val done = running.copy(
            state = TurnState.TURN_STATE_DONE, ended_at_ms = now + 4_000, activity_kind = ToolKind.TOOL_KIND_UNSPECIFIED, activity = "",
            answer = "推到 main 了，CI 在跑。", digest = "$text → 推到 main 了，CI 在跑",
            steps = listOf(Step(kind = StepKind.STEP_KIND_TOOLS, tools = listOf(ToolTally(ToolKind.TOOL_KIND_RUN, 2)), count = 2,
                seq_from = running.seq_from, seq_to = running.seq_to, started_at_ms = now, ended_at_ms = now + 3_000)),
        )
        return running to done
    }

    /** What the agent suggests next on a session's page. */
    fun suggestion(key: String): String = if (key.endsWith("/s-csv")) "让 agent 推到 main" else ""

    /** A made-up turn's words and answer; [team]: the team's, with [midway] its reports taken in meanwhile. */
    private data class Ask(val prompt: String, val answer: String, val team: Boolean = false, val midway: List<String> = emptyList())

    /** Made-up turns for a session's page: three done, one running. */
    fun turns(key: String): List<Turn>? {
        if (!enabled()) return null
        val now = System.currentTimeMillis()
        val s = (sessions(now) + boardSessions(now)).firstOrNull { it.ref.key() == key } ?: return null
        if (s.ref?.session_id == "s-csv") return csvTurns(now)
        // The team's words (from_team, docs/layout.md §11.3): a leader's task, workers' questions and reports taken
        // in midway, a leader's call for help.
        val reports = listOf("Worker「写文档」做完：README 补了日股一节", "Worker「解析器」：选择题写完了")
        val asks = when (s.role) {
            SessionRole.SESSION_ROLE_WORKER -> listOf(Ask("写 parser/jp.go，格式照 hk.go", "读了 hk.go，列出 4 种题型"), Ask("先做选择题和填空", "两种写完，单测过"))
            SessionRole.SESSION_ROLE_LEADER -> listOf(
                Ask("你是 Leader。任务：#22 日股题型，格式照港股题。拆成几件，开 Worker 去做，做完调 bonfire team done。", "定了计划：拆成 4 件，开了 4 个 Worker", team = true),
                Ask("Worker「写测试」做完：22 个用例，都过", "看过测试，22 个都过", team = true, midway = reports),
                Ask("Worker「查兼容」问：要不要连港股一起支持？", "拿不准，转给你了", team = true),
            )
            SessionRole.SESSION_ROLE_KEEPER -> listOf(
                Ask("把 #22 和 #23 开起来", "开了两个 Leader：#22 日股题型、#23 题库去重"),
                // A leader's word taken in midway in the user's turn: a line where it came.
                Ask("#24 照 #22 做", "开了 Leader「#24 港股题型」", midway = listOf("Leader「#22 日股题型」：解析器的接口定了")),
                // Two of the team's in a row: one line on the first.
                Ask("Leader「#24 港股题型」求助：#24 的港股样例和 #22 的版式不一样，要不要等 #22 定了再动？", "转给你了：等不等 #22 的版式", team = true),
                Ask("Leader「#23 题库去重」问：重复的题留哪一道？", "让它留最新的那道", team = true),
            )
            else -> listOf(Ask("把 #20 也修了", "改了 4 个文件，测试都过了"), Ask("#21 一起，修完先别发版", "修好 #21，发了 0.10.2"))
        }
        val done = asks.mapIndexed { i, (p, a, team, midway) ->
            val at = now - (asks.size - i + 1) * 40 * MIN
            val from = (i * 10 + 1).toLong()
            Turn(
                turn_id = "t$i", prompt = p, answer = "$a。\n\n细节：照着原来的写法，没动别的文件。", state = TurnState.TURN_STATE_DONE,
                started_at_ms = at, ended_at_ms = at + 6 * MIN, seq_from = from, seq_to = from + 8,
                // The daemon writes the team's like the user's: what was asked, then what came of it.
                digest = if (team) "${p.substringBefore('：')} → $a" else "你：$p → $a", from_team = team,
                interjections = midway, team_interjections = midway.indices.toList(),
                // Where the words came, so they show there (the turn's work, then its answer).
                interjection_seqs = midway.indices.map { from + 2L + it },
                steps = if (midway.isEmpty()) emptyList() else listOf(
                    Step(kind = StepKind.STEP_KIND_TOOLS, tools = listOf(ToolTally(ToolKind.TOOL_KIND_READ, 3)), count = 3, seq_from = from + 1, seq_to = from + 1,
                        started_at_ms = at, ended_at_ms = at + 2 * MIN),
                    Step(kind = StepKind.STEP_KIND_TEXT, text = "$a。\n\n细节：照着原来的写法，没动别的文件。", seq_from = from + 6, seq_to = from + 6),
                ),
            )
        }
        val last = Turn(
            turn_id = "t-last", prompt = "顺手看看 ${s.goal()} 还差什么",
            answer = if (s.state == SessionState.SESSION_STATE_WORKING) "" else "还差两处：说明里的例子和一个边界情况。我先把例子补上。",
            state = if (s.state == SessionState.SESSION_STATE_WORKING) TurnState.TURN_STATE_RUNNING else TurnState.TURN_STATE_DONE,
            started_at_ms = now - 10 * MIN, ended_at_ms = if (s.state == SessionState.SESSION_STATE_WORKING) 0 else now - 4 * MIN,
            activity_kind = ToolKind.TOOL_KIND_EDIT, activity = "parser/jp.go", seq_from = 100, seq_to = 120,
        )
        return done + last
    }

    /**
     * One of everything the session page groups (docs/layout.md §11.3): an
     * earlier conversation, /clear, the user's turns with background tasks and
     * wakeups after them, an old turn without a digest, new digests and old ones
     * ("你：…"), turns since the user last looked, and the latest waiting on a card.
     */
    private fun csvTurns(now: Long): List<Turn> {
        var seq = 0L
        fun t(
            id: String, ago: Long, took: Long = 4, prompt: String = "", digest: String = "", answer: String = "", start: String? = null,
            startText: String = "", tools: List<ToolTally> = emptyList(),
        ): Turn {
            val at = now - ago * MIN
            val from = ++seq
            seq += 8
            val steps = listOfNotNull(
                start?.let { Step(kind = StepKind.STEP_KIND_NOTICE, label = it, text = startText, seq_from = from, seq_to = from, started_at_ms = at, ended_at_ms = at) },
                tools.takeIf { it.isNotEmpty() }?.let {
                    Step(kind = StepKind.STEP_KIND_TOOLS, tools = it, count = it.sumOf { c -> c.count }, seq_from = from + 1, seq_to = from + 6,
                        started_at_ms = at, ended_at_ms = at + (took - 1) * MIN)
                },
            )
            return Turn(
                turn_id = id, prompt = prompt, answer = answer, digest = digest, state = TurnState.TURN_STATE_DONE, steps = steps,
                started_at_ms = at, ended_at_ms = at + took * MIN, seq_from = from, seq_to = seq,
            )
        }
        fun command(id: String, ago: Long, prompt: String) = Turn(
            turn_id = id, prompt = prompt, state = TurnState.TURN_STATE_DONE, started_at_ms = now - ago * MIN, ended_at_ms = now - ago * MIN,
            steps = listOf(Step(kind = StepKind.STEP_KIND_NOTICE, label = "local_command")), seq_from = ++seq, seq_to = seq,
        )
        val read = ToolTally(ToolKind.TOOL_KIND_READ, 5)
        val run = ToolTally(ToolKind.TOOL_KIND_RUN, 3)
        val edit = ToolTally(ToolKind.TOOL_KIND_EDIT, 4)
        return listOf(
            // The earlier conversation.
            t("a1", 300, prompt = "登录页登录完跳回首页了，应该回到原来那页", digest = "修登录页跳转 → 改了 redirect 参数，登录完回到原页面",
                answer = "改好了：登录完按 redirect 参数回到原页面。", tools = listOf(read, edit)),
            t("a2", 290, start = "task_notification", startText = "e2e tests finished", digest = "e2e 全过，12 个用例"),
            // From before the hub wrote digests.
            t("a3", 270, prompt = "顺便把「记住我」也修了", answer = "看了一下「记住我」。\n\n改好了：cookie 的过期时间原来是 0。测试也补了。", tools = listOf(read, edit)),
            command("a4", 262, "/model opus"),
            t("a5", 260, prompt = "发个补丁版", digest = "你：发个补丁版 → 发了 0.10.1", answer = "发了 0.10.1。", tools = listOf(run)),
            command("clear", 135, "/clear"),
            // This conversation.
            t("b1", 134, 18, prompt = "导出页的 CSV 太慢，看看为什么", digest = "导出页的 CSV 太慢，看看为什么 → 是 N+1：每行单独查一次用户表",
                answer = "找到了：是 N+1，每行单独查一次用户表。", tools = listOf(read, run)),
            t("b2", 116, start = "task_notification", startText = "bench export finished", digest = "后台基准：1 万行 41 秒，查询占 38 秒"),
            // Went on by itself: no prompt, no notice.
            t("b2b", 113, 2, digest = "又看了另外两个导出查询，没有 N+1"),
            t("b3", 110, 18, prompt = "那就改吧，顺便加分页", digest = "你：那就改吧，顺便加分页 → 改了 4 个文件，加了分页，38 个测试全过",
                answer = "改了 4 个文件，加了分页，38 个测试全过。", tools = listOf(read, edit, run)),
            t("b4", 80, start = "task_notification", startText = "review finished", digest = "审查发现 2 处空指针，已修"),
            t("b5", 70, start = "task_notification", startText = "bench export finished", digest = "再跑基准：1 万行 41 秒 → 3.2 秒"),
            t("b6", 61, start = "wakeup", startText = "看一眼 CI", digest = "CI 通过"),
            t("b7", 6, 4, prompt = "发个预发布", tools = listOf(read, edit, run),
                answer = "打了 `v0.10.2-rc1`，CHANGELOG 也补上了：\n\n- 导出改成批量查用户，1 万行 41 秒 → 3.2 秒\n- 导出接口加了 `page`、`pageSize`\n\nCI 通过。要推到 main 吗？"),
        )
    }
}
