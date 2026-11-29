import Testing
@testable import Bonfire

struct TurnToolsTests {
    @Test func updatesKeepTheFirstPositionAndPairAcrossGroups() {
        let call = Item.with {
            $0.kind = .toolUse
            $0.seq = 1
            $0.tsMs = 1000
            $0.toolUseID = "edit"
            $0.toolName = "Edit"
            $0.toolInput = "{}"
        }
        let text = Item.with { $0.seq = 2; $0.kind = .text; $0.text = "Editing" }
        let update = Item.with {
            $0.kind = .toolUse
            $0.seq = 3
            $0.toolUseID = "edit"
            $0.toolKind = .edit
            $0.toolSummary = "Update file"
            $0.filePath = "a.txt"
            $0.diff = "-old\n+new"
            $0.linesAdded = 1
            $0.linesRemoved = 1
        }
        let result = Item.with {
            $0.kind = .toolResult
            $0.seq = 4
            $0.toolUseID = "edit"
            $0.diff = "+final"
            $0.linesAdded = 1
        }
        let tools = TurnTools([call, text, update, result])
        #expect(tools.calls.count == 1)
        let merged = tools.calls[1]
        #expect(merged?.tsMs == 1000 && merged?.toolName == "Edit" && merged?.toolInput == "{}")
        #expect(merged?.toolKind == .edit && merged?.toolSummary == "Update file" && merged?.filePath == "a.txt")
        #expect(merged?.diff == "+final" && merged?.linesAdded == 1 && merged?.linesRemoved == 0)
        #expect(tools.results["edit"] == result)
    }
}
