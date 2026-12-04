import DJOneHubPhoneCore
import XCTest

@testable import DJOneHubPhone

@MainActor final class PhoneAgentCallsTests: XCTestCase {
  private func makeRecord(relay: String = "https://relay.example", modules: [String] = ["line-1", "line-2"]) throws -> StoredIdentity {
    let formatter = ISO8601DateFormatter()
    let data = try JSONSerialization.data(withJSONObject: [
      "version": 1,
      "relay": relay,
      "seed": Data(repeating: 1, count: 32).base64EncodedString(),
      "phase": "ready",
      "tokens": [
        "access_token": String(repeating: "a", count: 43),
        "refresh_token": String(repeating: "b", count: 43),
        "refresh_expires_at": formatter.string(from: Date().addingTimeInterval(86400)),
        "principal": [
          "id": "phone-1",
          "tenant": "t1",
          "kind": "installation",
          "hub_id": "hub-1",
          "modules": modules,
          "version": 1,
          "access_expires_at": formatter.string(from: Date().addingTimeInterval(3600)),
        ],
      ],
    ])
    return try Wire.decoder().decode(StoredIdentity.self, from: data)
  }

  func testStoreMergesPreservesOfflineLineAndPersistsCache() throws {
    let url = FileManager.default.temporaryDirectory
      .appendingPathComponent(UUID().uuidString)
      .appendingPathComponent("agent-calls.json")
    defer { try? FileManager.default.removeItem(at: url.deletingLastPathComponent()) }

    let record = try makeRecord()
    let store = PhoneAgentCallStore(url: url)
    let t1 = Date(timeIntervalSince1970: 1_764_835_200)
    let t2 = t1.addingTimeInterval(600)
    let rev1 = String(repeating: "a", count: 64)
    let rev2 = String(repeating: "b", count: 64)

    let call1 = AgentCallRecord(
      call_id: "c-1", number: "13800000001", direction: "incoming", provider: "qwen",
      started_at: t1, ended_at: t1.addingTimeInterval(45),
      messages: [AgentCallMessage(role: "caller", text: "你好，快递到了", at: t1)],
      recording_available: true
    )
    let call2 = AgentCallRecord(
      call_id: "c-2", number: "13800000002", direction: "incoming", provider: "minimax",
      started_at: t2, ended_at: nil,
      messages: [AgentCallMessage(role: "ai", text: "您好，请问有什么事？", at: t2)],
      recording_available: false
    )

    store.apply(
      result: .updated(revision: rev1, publishedAt: t2, modules: [
        "line-1": AgentCallModule(id: "line-1", known: true, total: 1, calls: [call1]),
        "line-2": AgentCallModule(id: "line-2", known: true, total: 1, calls: [call2]),
      ]),
      record: record
    )
    XCTAssertEqual(store.items.map(\.record.call_id), ["c-2", "c-1"])

    // When line-1 goes offline (known=false), its cached record stays visible.
    store.apply(
      result: .updated(revision: rev2, publishedAt: t2.addingTimeInterval(30), modules: [
        "line-1": AgentCallModule(id: "line-1", known: false, total: 0, calls: []),
        "line-2": AgentCallModule(id: "line-2", known: true, total: 1, calls: [call2]),
      ]),
      record: record
    )
    XCTAssertEqual(store.items.map(\.record.call_id), ["c-2", "c-1"])

    // Restoring from disk with the same principal succeeds; different relay clears.
    let restored = PhoneAgentCallStore(url: url)
    restored.bind(record: record)
    XCTAssertEqual(restored.items.map(\.record.call_id), ["c-2", "c-1"])
    XCTAssertEqual(restored.revision, rev2)

    let other = PhoneAgentCallStore(url: url)
    other.bind(record: try makeRecord(relay: "https://other.example"))
    XCTAssertTrue(other.items.isEmpty)
  }

  func testPreviewAndFormattingMatchWebSemantics() {
    let start = Date(timeIntervalSince1970: 1_764_835_200)
    let record = AgentCallRecord(
      call_id: "c-1", number: "13800000001", direction: "incoming", provider: "qwen",
      started_at: start, ended_at: start.addingTimeInterval(75),
      messages: [
        AgentCallMessage(role: "caller", text: "您好，您的顺丰快递已经放在小区东门丰巢柜了", at: start),
        AgentCallMessage(role: "ai", text: "好的，我已记下，谢谢您", at: start.addingTimeInterval(5)),
      ],
      recording_available: true
    )
    let item = PhoneAgentCallItem(moduleID: "line-1", record: record)
    XCTAssertEqual(item.durationTitle, "1 分 15 秒")
    XCTAssertEqual(item.metaSummary, "AI · qwen · 1 分 15 秒 · 2 条转写")
    XCTAssertEqual(item.previewText(matching: ""), "好的，我已记下，谢谢您")
    XCTAssertTrue(item.previewText(matching: "丰巢柜").contains("丰巢柜"))
  }
}
