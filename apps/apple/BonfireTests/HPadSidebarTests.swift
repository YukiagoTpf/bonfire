import Testing
@testable import Bonfire

@MainActor
struct HPadSidebarTests {
    @Test func reselectingReturnsToRootOnlyInTheActiveSpace() {
        let memory = SpaceViewMemory()
        let activeNav = memory.navigator(for: "personal")
        let otherNav = memory.navigator(for: "work")
        memory.setPadDestination(.settings, for: "work")
        activeNav.path = [.avatars]
        otherNav.path = [.homeRules]
        var selection: HPadDestination? = memory.padDestination(for: "personal")

        HPadDestination.fireKeeper.activate(selection: &selection, nav: activeNav)

        #expect(selection == .fireKeeper)
        #expect(activeNav.path.isEmpty)
        #expect(memory.padDestination(for: "work") == .settings)
        #expect(otherNav.path == [.homeRules])
    }

    @Test func selectingAnotherRowChangesTheDestination() {
        let nav = Navigator()
        var selection: HPadDestination? = .fireKeeper

        HPadDestination.settings.activate(selection: &selection, nav: nav)

        #expect(selection == .settings)
    }
}
