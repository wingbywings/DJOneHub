import XCTest
@testable import DJOneHubPhoneCore

final class AgentCallsTests: XCTestCase {
  private let rev = String(repeating: "a", count: 64)

  func decode(_ body: String, principal: Principal? = nil) throws -> AgentCallSyncResult {
    try Wire.decoder().decode(AgentCallsResponse.self, from: Data(body.utf8))
      .validated(principal: principal ?? PhoneTests().principal())
  }

  func testValidatesScopedResponseAndUnchanged() throws {
    let ok = try decode(#"""
      {
        "hub_id": "hub",
        "available": true,
        "revision": "\#(rev)",
        "published_at": "2026-12-04T08:00:00Z",
        "modules": [
          {
            "id": "module",
            "known": true,
            "total": 1,
            "calls": [
              {
                "call_id": "1764835200000-1",
                "number": "13800000000",
                "direction": "incoming",
                "provider": "qwen",
                "started_at": "2026-12-04T07:59:00Z",
                "ended_at": "2026-12-04T07:59:42Z",
                "messages": [
                  {"role": "caller", "text": "快递到了", "at": "2026-12-04T07:59:05Z"},
                  {"role": "ai", "text": "请放丰巢柜", "at": "2026-12-04T07:59:08Z"}
                ],
                "recording_available": true
              }
            ]
          }
        ]
      }
      """#)
    guard case let .updated(revision, _, modules) = ok else { return XCTFail("expected updated") }
    XCTAssertEqual(revision, rev)
    XCTAssertEqual(modules["module"]?.calls.count, 1)
    XCTAssertEqual(modules["module"]?.calls.first?.durationSeconds, 42)
    XCTAssertEqual(modules["module"]?.calls.first?.messages.count, 2)

    let unchanged = try decode(#"{"hub_id":"hub","available":true,"revision":"\#(rev)","unchanged":true,"modules":[]}"#)
    guard case let .unchanged(unchangedRev, _) = unchanged else { return XCTFail("expected unchanged") }
    XCTAssertEqual(unchangedRev, rev)

    for bad in [
      #"{"hub_id":"foreign","available":true,"revision":"\#(rev)","modules":[{"id":"module","known":true,"total":0,"calls":[]}]}"#,
      #"{"hub_id":"hub","available":false,"modules":[{"id":"module","known":false,"total":0,"calls":[]}]}"#,
      #"{"hub_id":"hub","available":true,"revision":"\#(rev)","modules":[]}"#,
      #"{"hub_id":"hub","available":true,"revision":"\#(rev)","modules":[{"id":"module","known":false,"total":1,"calls":[]}]}"#,
      #"{"hub_id":"hub","available":true,"revision":"bad","unchanged":true,"modules":[]}"#,
      #"{"hub_id":"hub","available":true,"revision":"\#(rev)","modules":[{"id":"module","known":true,"total":1,"calls":[{"call_id":"../bad","direction":"incoming","started_at":"2026-12-04T07:59:00Z","messages":[],"recording_available":false}]}]}"#,
      #"{"hub_id":"hub","available":true,"revision":"\#(rev)","modules":[{"id":"module","known":true,"total":1,"calls":[{"call_id":"ok-1","direction":"incoming","started_at":"2026-12-04T07:59:00Z","messages":[{"role":"system","text":"x","at":"2026-12-04T07:59:01Z"}],"recording_available":false}]}]}"#,
    ] {
      XCTAssertThrowsError(try decode(bad), bad)
    }
  }

  func testCacheIsScopedToRelayInstallationAndHub() throws {
    let p = PhoneTests().principal()
    let started = Date(timeIntervalSince1970: 1_764_835_200)
    let call = AgentCallRecord(
      call_id: "c1", number: "13800000000", direction: "incoming", provider: "qwen",
      started_at: started, ended_at: started.addingTimeInterval(15),
      messages: [AgentCallMessage(role: "caller", text: "你好", at: started)],
      recording_available: true
    )
    let mod = AgentCallModule(id: "module", known: true, total: 1, calls: [call])
    let cache = AgentCallCache(relay: "https://relay.example", principal: p, revision: rev, publishedAt: started, modules: ["module": mod])
    let data = try Wire.encoder().encode(cache)
    let restored = try AgentCallCache.restore(data, relay: "https://relay.example", principal: p)
    XCTAssertEqual(restored.revision, rev)
    XCTAssertEqual(restored.modules["module"]?.calls.first?.call_id, "c1")
    XCTAssertThrowsError(try AgentCallCache.restore(data, relay: "https://other.example", principal: p))
  }

  @MainActor func testFetchUsesAccessWithoutRotatingCredentials() async throws {
    let vault = MemoryVault(), http = MockHTTP()
    let tokens = PhoneTests().tokens(Date().addingTimeInterval(900))
    let stored = StoredIdentity(relay: "https://relay.example", seed: Data(repeating: 1, count: 32), phase: "ready", tokens: tokens)
    vault.data = try Wire.encoder().encode(stored)
    let original = vault.data
    vault.failReplace = true
    http.response = { path, body in
      XCTAssertEqual(path, "/v1/agent-calls")
      XCTAssertEqual(body, Data(#"{"revision":"\#(self.rev)"}"#.utf8))
      return Data(#"{"hub_id":"hub","available":true,"revision":"\#(self.rev)","unchanged":true,"modules":[]}"#.utf8)
    }
    let identity = PhoneIdentity(vault: vault, http: http)
    let result = try await identity.agentCalls(revision: rev)
    guard case .unchanged = result else { return XCTFail("expected unchanged") }
    XCTAssertEqual(http.accessTokens, [tokens.access_token])
    XCTAssertEqual(vault.data, original)
  }

  func testNotificationDecodeValidatesPrincipalScope() throws {
    let p = PhoneTests().principal()
    let good = #"""
      {
        "aps": {"alert": {"title": "AI 已接听 · 13800000000", "body": "快递已放丰巢"}},
        "agent_call": {
          "id": "\#(rev)",
          "hub_id": "hub",
          "module_id": "module",
          "installation_id": "\#(p.id)",
          "call_id": "1764835200000-1",
          "number": "13800000000",
          "timestamp": "2026-12-04T08:00:00Z"
        }
      }
      """#
    let decoded = try AgentCallNotification.decode(Data(good.utf8), principal: p)
    XCTAssertEqual(decoded.call_id, "1764835200000-1")
    XCTAssertEqual(decoded.module_id, "module")

    let foreignHub = good.replacingOccurrences(of: #""hub_id": "hub""#, with: #""hub_id": "other""#)
    XCTAssertThrowsError(try AgentCallNotification.decode(Data(foreignHub.utf8), principal: p))
    let foreignModule = good.replacingOccurrences(of: #""module_id": "module""#, with: #""module_id": "other""#)
    XCTAssertThrowsError(try AgentCallNotification.decode(Data(foreignModule.utf8), principal: p))
  }
}
