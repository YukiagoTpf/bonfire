import Foundation
import Testing
@testable import Bonfire

struct PluginManagementTests {
    // MARK: - Capability & owner role gating (ui-guidelines 1.11)

    @Test func gatingRequiresOwnerRoleAndPluginsCapability() {
        #expect(PluginAccess.canManagePlugins(role: "owner", capabilities: ["runtime", "ledger", "plugins"]) == true)
        #expect(PluginAccess.canManagePlugins(role: "limited", capabilities: ["runtime", "ledger", "plugins"]) == false)
        #expect(PluginAccess.canManagePlugins(role: "readonly", capabilities: ["plugins"]) == false)
        #expect(PluginAccess.canManagePlugins(role: "owner", capabilities: ["runtime", "ledger"]) == false)
        #expect(PluginAccess.canManagePlugins(role: "owner", capabilities: []) == false)
    }

    // MARK: - Revision ordering (protocol §11.13)

    @Test func catalogDropsOlderRevisionsPerMachine() {
        var catalog = PluginCatalogState()
        let rev5 = Bonfire_V1_PluginState.with {
            $0.machineID = "my-mac"
            $0.revision = 5
            $0.online = true
            $0.supported = true
            $0.installed = [.with { $0.manifest = .with { $0.pluginID = "work-im"; $0.version = "0.2.0" } }]
        }
        let rev4 = Bonfire_V1_PluginState.with {
            $0.machineID = "my-mac"
            $0.revision = 4
            $0.online = true
            $0.supported = true
            $0.installed = []
        }
        let rev6 = Bonfire_V1_PluginState.with {
            $0.machineID = "my-mac"
            $0.revision = 6
            $0.online = true
            $0.supported = true
            $0.installed = []
        }

        #expect(catalog.apply(rev5) == true)
        #expect(catalog.state(for: "my-mac")?.revision == 5)
        #expect(catalog.state(for: "my-mac")?.installed.count == 1)

        // Older snapshot is dropped.
        #expect(catalog.apply(rev4) == false)
        #expect(catalog.state(for: "my-mac")?.revision == 5)
        #expect(catalog.state(for: "my-mac")?.installed.count == 1)

        // Newer snapshot replaces it.
        #expect(catalog.apply(rev6) == true)
        #expect(catalog.state(for: "my-mac")?.revision == 6)
        #expect(catalog.state(for: "my-mac")?.installed.isEmpty == true)
    }

    // MARK: - Preview / confirm diff & expiry (ui-guidelines 6.6)

    @Test func approvalPermissionDiffAndExpiryDetection() {
        let approval = Bonfire_V1_PluginApproval.with {
            $0.token = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
            $0.expiresAtMs = 1_700_000_120_000
            $0.before = .with {
                $0.pluginID = "work-im"
                $0.version = "0.2.0"
                $0.permissions = ["fleet.read"]
            }
            $0.after = .with {
                $0.pluginID = "work-im"
                $0.version = "0.3.0"
                $0.permissions = ["fleet.read", "notify", "network:im.example.com"]
            }
        }

        let added = PluginApprovalHelper.addedPermissions(approval)
        #expect(added == Set(["notify", "network:im.example.com"]))
        #expect(PluginApprovalHelper.isExpired(approval, nowMs: 1_700_000_119_999) == false)
        #expect(PluginApprovalHelper.isExpired(approval, nowMs: 1_700_000_120_000) == true)

        var installOnly = approval
        installOnly.clearBefore()
        #expect(PluginApprovalHelper.addedPermissions(installOnly) == Set(["fleet.read", "notify", "network:im.example.com"]))
    }

    // MARK: - Config schema validation (string, path, bool, int)

    @Test func configValidationMatchesDaemonRules() {
        #expect(PluginValidation.validateSetting(type: "string", raw: "ops") == .success("ops"))
        if case .failure = PluginValidation.validateSetting(type: "string", raw: "bad\0val") {
            // expected
        } else {
            Issue.record("expected NUL byte in string to fail")
        }

        #expect(PluginValidation.validateSetting(type: "path", raw: "/opt/plugins/work-im") == .success("/opt/plugins/work-im"))
        if case .failure = PluginValidation.validateSetting(type: "path", raw: "relative/path") {
            // expected
        } else {
            Issue.record("expected relative path to fail")
        }

        #expect(PluginValidation.validateSetting(type: "bool", raw: "true") == .success("true"))
        #expect(PluginValidation.validateSetting(type: "bool", raw: "false") == .success("false"))
        if case .failure = PluginValidation.validateSetting(type: "bool", raw: "1") {
            // expected
        } else {
            Issue.record("expected non-bool value to fail")
        }

        #expect(PluginValidation.validateSetting(type: "int", raw: "42") == .success("42"))
        #expect(PluginValidation.validateSetting(type: "int", raw: "-7") == .success("-7"))
        if case .failure = PluginValidation.validateSetting(type: "int", raw: "3.14") {
            // expected
        } else {
            Issue.record("expected float for int setting to fail")
        }
    }

    // MARK: - Write-only secret validation, wiping & TLS error mapping (ui-guidelines 6.5)

    @Test func secretValidationWipingAndTlsErrorMapping() {
        if case .failure = PluginValidation.validateSecret("") {
            // expected
        } else {
            Issue.record("empty secret must fail")
        }

        if case .failure = PluginValidation.validateSecret("bad\0secret") {
            // expected
        } else {
            Issue.record("NUL secret must fail")
        }

        let oversized = String(repeating: "a", count: PluginValidation.maxSecretBytes + 1)
        if case .failure = PluginValidation.validateSecret(oversized) {
            // expected
        } else {
            Issue.record("oversized secret must fail")
        }

        switch PluginValidation.validateSecret("secret-token-value\n") {
        case .success(var bytes):
            #expect(String(data: bytes, encoding: .utf8) == "secret-token-value")
            PluginValidation.wipeData(&bytes)
            #expect(bytes.isEmpty)
        case .failure(let err):
            Issue.record("expected valid secret, got \(err)")
        }

        let tlsMsg = PluginValidation.errorMessage(code: "forbidden", message: "both plugin secret connections must use TLS")
        #expect(tlsMsg.contains("TLS"))
    }

    // MARK: - Source validation & audit pagination

    @Test func sourceValidationAndAuditPagination() {
        let validGit = Bonfire_V1_PluginSource.with {
            $0.name = "internal"
            $0.kind = "git"
            $0.url = "https://git.example.com/team/plugins.git"
            $0.ref = "main"
            $0.trust = "ask"
        }
        #expect(PluginValidation.validateSource(validGit) == nil)

        let pinnedEmpty = Bonfire_V1_PluginSource.with {
            $0.name = "internal"
            $0.kind = "git"
            $0.url = "https://git.example.com/team/plugins.git"
            $0.ref = "main"
            $0.trust = "pinned"
        }
        #expect(PluginValidation.validateSource(pinnedEmpty) != nil)

        let badDir = Bonfire_V1_PluginSource.with {
            $0.name = "local-dev"
            $0.kind = "dir"
            $0.path = "relative/dir"
            $0.trust = "ask"
        }
        #expect(PluginValidation.validateSource(badDir) != nil)

        let goodDir = Bonfire_V1_PluginSource.with {
            $0.name = "local-dev"
            $0.kind = "dir"
            $0.path = "/opt/local-plugins"
            $0.trust = "ask"
        }
        #expect(PluginValidation.validateSource(goodDir) == nil)

        var pager = PluginAuditPager()
        pager.applyFirst(.with {
            $0.entries = [
                .with { $0.id = 10; $0.action = "set_secret"; $0.result = "ok" },
                .with { $0.id = 9; $0.action = "install"; $0.result = "ok" },
            ]
            $0.nextBeforeID = 9
        })
        #expect(pager.entries.map(\.id) == [10, 9])
        #expect(pager.hasMore == true)

        pager.append(.with {
            $0.entries = [
                .with { $0.id = 9; $0.action = "install"; $0.result = "ok" }, // duplicate ignored
                .with { $0.id = 8; $0.action = "add_source"; $0.result = "ok" },
            ]
            $0.nextBeforeID = 0
        })
        #expect(pager.entries.map(\.id) == [10, 9, 8])
        #expect(pager.hasMore == false)
    }

    #if DEBUG
    @Test @MainActor func demoStoreExercisesPreviewConfirmExpirySecretsConfigAndPurge() {
        let store = DemoPluginStore()
        // Preview install issues a token; invalid/expired token returns .expired; valid token installs.
        let preview = store.install(machineID: "my-mac", pluginID: "ops-alerts", source: "internal", token: "")
        guard case .approval(let approval) = preview else {
            Issue.record("expected preview approval for install")
            return
        }
        let badConfirm = store.install(machineID: "my-mac", pluginID: "ops-alerts", source: "internal", token: "EXPIREDTOKEN00000000000000")
        if case .expired(.expired, _) = badConfirm {
            // expected
        } else {
            Issue.record("expected .expired for unknown/expired token")
        }
        let okConfirm = store.install(machineID: "my-mac", pluginID: "ops-alerts", source: "internal", token: approval.token)
        if case .done = okConfirm {
            // expected
        } else {
            Issue.record("expected .done for valid confirmation token")
        }
        let afterInstall = store.allStates().first(where: { $0.machineID == "my-mac" })
        #expect(afterInstall?.installed.contains(where: { $0.manifest.pluginID == "ops-alerts" }) == true)

        // Write-only secret flips `set` to true and clears missing-secret problem.
        #expect(store.setSecret(machineID: "my-mac", pluginID: "work-im", name: "WEBHOOK_SIGNING_KEY", hasBytes: true) == nil)
        let workIM = store.allStates().first(where: { $0.machineID == "my-mac" })?.installed.first(where: { $0.manifest.pluginID == "work-im" })
        #expect(workIM?.secrets.first(where: { $0.name == "WEBHOOK_SIGNING_KEY" })?.set == true)
        #expect(workIM?.problems.contains(where: { $0.contains("WEBHOOK_SIGNING_KEY") }) == false)

        // Remove with purge drops installed plugin.
        #expect(store.remove(machineID: "my-mac", pluginID: "ops-alerts", purge: true) == nil)
        let afterRemove = store.allStates().first(where: { $0.machineID == "my-mac" })
        #expect(afterRemove?.installed.contains(where: { $0.manifest.pluginID == "ops-alerts" }) == false)
    }
    #endif
}
