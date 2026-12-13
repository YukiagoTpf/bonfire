import Foundation

// SessionModel keeps the typed notices on Turn, including unknown outcomes.
extension Turn {
    var launchedWorkerKeys: [String] { launchedWorkers.map(\.key) }
    var wakeWorkerKeys: [String] { workerNotices.filter(\.hasWorker).map(\.worker.key) }
}
