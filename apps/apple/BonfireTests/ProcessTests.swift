import Testing
@testable import Bonfire

struct ProcessTests {
    @Test func pathsMatchWindowsAndRootBoundaries() {
        #expect(relPath(#"c:\WORK\project\Sources\main.swift"#, #"C:\work\project\"#) == "Sources/main.swift")
        #expect(relPath(#"D:\main.swift"#, #"D:\"#) == "main.swift")
        #expect(relPath("/work/project/", "/work/project") == ".")
        #expect(relPath("/work/project/main.swift", "/work/project///") == "main.swift")
        #expect(relPath("/main.swift", "/") == "main.swift")
        #expect(relPath("/work/project2/main.swift", "/work/project") == "/work/project2/main.swift")
    }
}
