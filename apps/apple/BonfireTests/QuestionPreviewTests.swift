import Foundation
import SwiftUI
import Testing
@testable import Bonfire

@MainActor
struct QuestionPreviewTests {
    private func samplePreviewQuestion(multiSelect: Bool = false, emptySecondPreview: Bool = false) -> Bonfire_V1_Question {
        .with {
            $0.id = "q-solo-pos"
            $0.header = "其他会话位置"
            $0.multiSelect = multiSelect
            $0.question = "你想要哪种？"
            $0.options = [
                .with {
                    $0.label = "其他会话提到顶层"
                    $0.description_p = "其他会话和电脑平级"
                    $0.preview = "∨ 其他会话\n    整理周报   my-mac"
                },
                .with {
                    $0.label = "留在电脑下，样子改成一行 (Recommended)"
                    $0.description_p = "每台电脑底下一行「其他会话 · 3」"
                    $0.preview = emptySecondPreview ? "" : "∨ 本机 · my-mac      8 个项目\n    ○ 其他会话            3  ›"
                },
                .with {
                    $0.label = "只改缩进"
                    $0.description_p = "只把「其他会话」小标题往里缩"
                    $0.preview = "∨ 本机 · my-mac\n    其他会话"
                },
            ]
        }
    }

    private func plainSingleQuestion() -> Bonfire_V1_Question {
        .with {
            $0.header = "语言"
            $0.question = "输出用中文还是英文？"
            $0.options = [
                .with { $0.label = "中文 (Recommended)" },
                .with { $0.label = "英文" },
            ]
        }
    }

    private func refusalError(_ refusal: Bonfire_V1_Refusal) -> HubError {
        let err = Bonfire_V1_Error.with {
            $0.code = "refused"
            $0.message = "refused"
            $0.refusal = .with {
                $0.refusal = refusal
                $0.delivery = .unknown
            }
        }
        return HubError(code: "refused", message: "refused", detail: err)
    }

    // MARK: - Layout choice

    @Test func layoutChoiceAdaptsToSizeClassWidthAndDynamicType() {
        // iPad / regular wide window -> side by side.
        #expect(QuestionPreviewLayout.resolve(horizontalSizeClass: .regular, availableWidth: 696) == .sideBySide)
        #expect(QuestionPreviewLayout.resolve(horizontalSizeClass: .regular, availableWidth: QuestionPreviewLayout.sideBySideMinWidth) == .sideBySide)
        // Before first geometry pass on regular width -> defaults straight to side-by-side.
        #expect(QuestionPreviewLayout.resolve(horizontalSizeClass: .regular, availableWidth: nil) == .sideBySide)

        // Compact (iPhone) -> stacked, collapsed behind 「看预览」.
        #expect(QuestionPreviewLayout.resolve(horizontalSizeClass: .compact, availableWidth: 370) == .stackedCollapsed)
        #expect(QuestionPreviewLayout.resolve(horizontalSizeClass: .compact, availableWidth: 800) == .stackedCollapsed)
        #expect(QuestionPreviewLayout.resolve(horizontalSizeClass: nil, availableWidth: 800) == .stackedCollapsed)

        // Regular size class in a narrow split view or accessibility text size -> stacked.
        #expect(QuestionPreviewLayout.resolve(horizontalSizeClass: .regular, availableWidth: 460) == .stackedCollapsed)
        #expect(QuestionPreviewLayout.resolve(horizontalSizeClass: .regular, availableWidth: 696, isAccessibilitySize: true) == .stackedCollapsed)
    }

    // MARK: - Preview selection & compact disclosure

    @Test func previewDefaultsToFirstInDisplayOrderAndRespondsToHoverAndPick() {
        let q = samplePreviewQuestion()
        var state = QuestionFormState(questions: [q])

        // Compact preview starts collapsed by default.
        #expect(state.previewExpanded == [false])
        state.togglePreview(for: 0)
        #expect(state.previewExpanded == [true])

        // Recommended option (original index 1) sorts first and previews before any pick.
        #expect(QuestionFormState.orderedIndices(for: q) == [1, 0, 2])
        #expect(state.previewOptionIndex(for: 0) == 1)

        // Pointer hover (iPad) temporarily previews the hovered option, then falls back.
        state.setHover(questionIndex: 0, originalIndex: 2, hovering: true)
        #expect(state.previewOptionIndex(for: 0) == 2)
        state.setHover(questionIndex: 0, originalIndex: 2, hovering: false)
        #expect(state.previewOptionIndex(for: 0) == 1)

        // Picking display index 1 (original index 0: 「独行提到顶层」) updates the preview.
        state.pick(questionIndex: 0, displayIndex: 1)
        #expect(state.previewOptionIndex(for: 0) == 0)

        // Hover overrides picked, and exiting hover restores picked (not first).
        state.setHover(questionIndex: 0, originalIndex: 2, hovering: true)
        #expect(state.previewOptionIndex(for: 0) == 2)
        state.setHover(questionIndex: 0, originalIndex: 2, hovering: false)
        #expect(state.previewOptionIndex(for: 0) == 0)
    }

    // MARK: - Pick does not answer

    @Test func pickDoesNotAnswerSingleChoiceWithPreviews() {
        let q = samplePreviewQuestion()
        var state = QuestionFormState(questions: [q])

        #expect(!state.oneTap)
        #expect(state.actionLabel == "就选这个")
        #expect(!state.actionEnabled)

        // Tapping an option only picks it; never submits immediately.
        let outcome = state.pick(questionIndex: 0, displayIndex: 0)
        #expect(outcome == .none)
        #expect(state.picked[0] == ["留在电脑下，样子改成一行 (Recommended)"])
        #expect(state.actionEnabled)

        // Switching the pick updates the selection and still does not submit.
        let second = state.pick(questionIndex: 0, displayIndex: 2)
        #expect(second == .none)
        #expect(state.picked[0] == ["只改缩进"])
    }

    @Test func plainSingleChoiceWithoutPreviewsStillSubmitsOnOneTap() {
        var state = QuestionFormState(questions: [plainSingleQuestion()])
        #expect(state.oneTap)
        #expect(state.actionLabel == nil)

        let outcome = state.pick(questionIndex: 0, displayIndex: 0)
        #expect(outcome == .submit)
        #expect(state.picked[0] == ["中文 (Recommended)"])
    }

    @Test func pagedQuestionWithPreviewsDoesNotAutoAdvance() {
        var state = QuestionFormState(questions: [samplePreviewQuestion(), plainSingleQuestion()])
        #expect(state.paged)
        #expect(state.actionLabel == "继续")
        #expect(!state.actionEnabled)

        let outcome = state.pick(questionIndex: 0, displayIndex: 0)
        #expect(outcome == .none)
        #expect(state.actionEnabled)
    }

    // MARK: - Optional note sent with pick

    @Test func wordsAloneAreNotAnAnswerForPreviewQuestionsAndNoteGoesWithPick() {
        let q = samplePreviewQuestion()
        var state = QuestionFormState(questions: [q])

        #expect(state.noteRowLabel(for: 0) == "加备注…")
        #expect(state.noteFieldPlaceholder(for: 0) == "加备注…")

        // Typing a note without picking an option cannot submit.
        state.texts[0] = "手机上只显示数字，不要箭头"
        #expect(!state.isAnswered(0))
        #expect(!state.actionEnabled)

        // Picking an option enables submission and sends both original label and note text.
        let outcome = state.pick(questionIndex: 0, displayIndex: 0)
        #expect(outcome == .none)
        #expect(state.isAnswered(0))
        #expect(state.actionEnabled)

        let res = state.buildResolution()
        #expect(res.answers.answers.count == 1)
        let ans = res.answers.answers[0]
        #expect(ans.question == q.question)
        #expect(ans.questionID == "q-solo-pos")
        #expect(ans.selected == ["留在电脑下，样子改成一行 (Recommended)"])
        #expect(ans.text == "手机上只显示数字，不要箭头")

        // Non-preview questions still accept free text alone.
        var plain = QuestionFormState(questions: [plainSingleQuestion()])
        #expect(plain.noteRowLabel(for: 0) == "其他回答…")
        plain.texts[0] = "中英混排"
        #expect(plain.isAnswered(0))
    }

    // MARK: - multiSelect with previews

    @Test func multiSelectWithPreviewsKeepsCheckboxesAndDoesNotCrashOnEmptyPreview() {
        let q = samplePreviewQuestion(multiSelect: true, emptySecondPreview: true)
        var state = QuestionFormState(questions: [q])

        #expect(!state.oneTap)
        #expect(state.actionLabel == "提交回答")
        #expect(state.noteRowLabel(for: 0) == "加备注…")

        // Words alone still do not answer a preview question.
        state.texts[0] = "两个都留着备用"
        #expect(!state.isAnswered(0))

        // First option has empty preview; still selects cleanly without crash.
        #expect(state.previewOptionIndex(for: 0) == 1)
        #expect(q.options[1].preview.isEmpty)

        // Toggle two options on, then uncheck the second.
        #expect(state.pick(questionIndex: 0, displayIndex: 0) == .none)
        #expect(state.pick(questionIndex: 0, displayIndex: 1) == .none)
        #expect(state.picked[0] == ["留在电脑下，样子改成一行 (Recommended)", "其他会话提到顶层"])
        #expect(state.previewOptionIndex(for: 0) == 0)
        #expect(state.isAnswered(0))

        // Uncheck second -> falls back to remaining picked option (original index 1).
        #expect(state.pick(questionIndex: 0, displayIndex: 1) == .none)
        #expect(state.picked[0] == ["留在电脑下，样子改成一行 (Recommended)"])
        #expect(state.previewOptionIndex(for: 0) == 1)

        let res = state.buildResolution()
        #expect(res.answers.answers[0].selected == ["留在电脑下，样子改成一行 (Recommended)"])
        #expect(res.answers.answers[0].text == "两个都留着备用")
    }

    // MARK: - Refusal words

    @Test func notConfirmedRefusalReadsClearlyAndOffersTerminal() {
        let f = cardAnswerFailure(for: refusalError(.notConfirmed))
        #expect(f.message == "没答上，去终端看看")
        #expect(f.offerTerminal)

        let draft = cardAnswerFailure(for: refusalError(.inputDraft))
        #expect(draft.message == "电脑上有人正在答这个问题，等一下再答")
        #expect(!draft.offerTerminal)

        let busy = cardAnswerFailure(for: refusalError(.busy))
        #expect(!busy.offerTerminal)

        let expired = cardAnswerFailure(for: HubError(code: "expired", message: "expired"))
        #expect(expired.message == "这个问题已经过期了")
        #expect(!expired.offerTerminal)

        let disconnected = cardAnswerFailure(for: HubError.disconnected)
        #expect(disconnected.message == "没连上 Firelink，连上再答")
        #expect(!disconnected.offerTerminal)
    }
}
