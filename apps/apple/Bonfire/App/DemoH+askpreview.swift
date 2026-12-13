#if DEBUG
import Foundation

extension DemoFleet {
    /// Debug fixture for question cards with monospace option previews
    /// (`BONFIRE_DEMO_ASK_PREVIEW=1|multi|fail`). Placeholder names only.
    static func applyAskPreviewDemo(_ f: inout Fleet, now: Int64) {
        guard let mode = ProcessInfo.processInfo.environment["BONFIRE_DEMO_ASK_PREVIEW"], !mode.isEmpty else {
            return
        }
        let min: Int64 = 60_000
        let ref = Bonfire_V1_SessionRef.with {
            $0.machineID = "my-mac"
            $0.envID = "native"
            $0.sessionID = "claude:l-askp"
        }
        f.sessions[ref.key] = .with {
            $0.ref = ref
            $0.agent = "claude"
            $0.model = "claude-opus-5-5"
            $0.title = "调整「其他会话」分组位置"
            $0.cwd = "/home/me/bonfire"
            $0.workspaceName = "bonfire"
            $0.projectID = "proj-bonfire"
            $0.role = .leader
            $0.state = .needsYou
            $0.hostStatus = .idle
            $0.attention = .waitingOnYou
            $0.emoji = "🧩"
            $0.updatedAtMs = now - min
            $0.seenAtMs = now - 10 * min
            $0.pendingInteractions = 1
            $0.brief = .with {
                $0.goal = "调整「其他会话」位置"
                $0.ask = "「其他会话」想放在电脑下面还是提到顶层？"
                $0.source = .digest
            }
        }
        let multi = mode == "multi"
        f.interactions["i-ask-preview"] = .with {
            $0.id = "i-ask-preview"
            $0.state = .pending
            $0.via = .screen
            $0.createdAtMs = now - min
            $0.session = ref
            $0.title = "其他会话位置"
            $0.question = .with {
                $0.questions = [
                    .with {
                        $0.header = "其他会话位置"
                        $0.multiSelect = multi
                        $0.question = "现在「其他会话」是每台电脑自己的一组（这台电脑上、不属于任何项目的会话），但小标题和「本机 · my-mac」一样顺着左边排、又没有箭头，看起来像和电脑平级。你想要哪种？"
                        $0.options = [
                            .with {
                                $0.label = "留在电脑下，样子改成一行 (Recommended)"
                                $0.description_p = "每台电脑底下一行「其他会话 · 3」，样子和项目行一样（带图标、同样缩进），点开展开会话。一眼看出它属于这台电脑，不会和电脑标题混。"
                                $0.preview = """
                                ∨ 本机 · my-mac      8 个项目
                                    bonfire
                                    notes
                                    …
                                    ○ 其他会话            3  ›
                                ∨ my-pc              4 个项目
                                    blog
                                    …
                                """
                            },
                            .with {
                                $0.label = "其他会话提到顶层"
                                $0.description_p = "其他会话和电脑平级，放在所有电脑下面；各台电脑的其他会话放在一起，每行写是哪台电脑。"
                                $0.preview = """
                                ∨ 本机 · my-mac      8 个项目
                                    bonfire
                                    …
                                ∨ my-pc              4 个项目
                                    blog
                                    …
                                ∨ 其他会话              3
                                    整理周报   my-mac
                                    写博客草稿…          my-mac
                                """
                            },
                            .with {
                                $0.label = "只改缩进"
                                $0.description_p = "结构不动，只把「其他会话」小标题往里缩，和项目名对齐，看起来是电脑的下一级。"
                                $0.preview = """
                                ∨ 本机 · my-mac      8 个项目
                                    bonfire
                                    …
                                    其他会话
                                      整理周报
                                      写博客草稿…
                                """
                            },
                        ]
                    },
                ]
            }
        }
    }

    static func askPreviewSessionTurns(_ key: String, now: Int64 = nowMs()) -> [Turn]? {
        guard key == "my-mac/native/claude:l-askp" else { return nil }
        let min: Int64 = 60_000
        return [
            .with {
                $0.turnID = "askp-1"
                $0.seqFrom = 1
                $0.seqTo = 4
                $0.prompt = "看下侧栏里「其他会话」的位置怎么改更顺眼，给几种摆法对比一下。"
                $0.answer = "整理了三种摆法和对应的结构预览，下面选定后我直接按这个方案改。"
                $0.state = .done
                $0.startedAtMs = now - 3 * min
                $0.endedAtMs = now - min
            },
        ]
    }
}
#endif
