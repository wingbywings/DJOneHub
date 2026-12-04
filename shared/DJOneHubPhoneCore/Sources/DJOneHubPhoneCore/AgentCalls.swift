import Foundation

/// One final transcript turn from an AI-handled call (`caller` or `ai`).
public struct AgentCallMessage: Codable, Equatable, Hashable, Sendable {
  public let role: String
  public let text: String
  public let at: Date

  public init(role: String, text: String, at: Date) {
    self.role = role
    self.text = text
    self.at = at
  }
}

/// Display-only projection of one AI-handled call synced from the Mac Hub.
/// Audio recordings stay on the Mac; only `recording_available` is synced.
public struct AgentCallRecord: Codable, Equatable, Hashable, Identifiable, Sendable {
  public let call_id: String
  public let number: String?
  public let direction: String
  public let provider: String?
  public let started_at: Date
  public let ended_at: Date?
  public let messages: [AgentCallMessage]
  public let recording_available: Bool
  public let truncated: Bool?

  public var id: String { call_id }

  public init(
    call_id: String,
    number: String? = nil,
    direction: String = "incoming",
    provider: String? = nil,
    started_at: Date,
    ended_at: Date? = nil,
    messages: [AgentCallMessage] = [],
    recording_available: Bool = false,
    truncated: Bool? = nil
  ) {
    self.call_id = call_id
    self.number = number
    self.direction = direction
    self.provider = provider
    self.started_at = started_at
    self.ended_at = ended_at
    self.messages = messages
    self.recording_available = recording_available
    self.truncated = truncated
  }

  public var isActive: Bool { ended_at == nil }
  public var isOutgoing: Bool { direction == "outgoing" }

  public var durationSeconds: Int? {
    guard let ended_at else { return nil }
    return max(0, Int(ended_at.timeIntervalSince(started_at).rounded()))
  }
}

public struct AgentCallModule: Codable, Equatable, Sendable {
  public let id: String
  public let known: Bool
  public let total: Int
  public let calls: [AgentCallRecord]

  public init(id: String, known: Bool, total: Int = 0, calls: [AgentCallRecord] = []) {
    self.id = id
    self.known = known
    self.total = total
    self.calls = calls
  }
}

public enum AgentCallSyncResult: Equatable, Sendable {
  case unchanged(revision: String, publishedAt: Date?)
  case updated(revision: String, publishedAt: Date?, modules: [String: AgentCallModule])
}

public struct AgentCallsResponse: Codable, Sendable {
  public let hub_id: String
  public let available: Bool
  public let revision: String?
  public let published_at: Date?
  public let unchanged: Bool?
  public let modules: [AgentCallModule]

  public func validated(principal: Principal) throws -> AgentCallSyncResult {
    guard hub_id == principal.hub_id else { throw PhoneError.invalidData }
    guard available else { throw PhoneError.unavailable }
    if unchanged == true {
      guard let revision, Self.validRevision(revision) else { throw PhoneError.invalidData }
      return .unchanged(revision: revision, publishedAt: published_at)
    }
    guard modules.count == principal.modules.count,
      Set(modules.map(\.id)) == Set(principal.modules),
      modules.allSatisfy(Self.validModule)
    else { throw PhoneError.invalidData }
    if let revision, !revision.isEmpty, !Self.validRevision(revision) {
      throw PhoneError.invalidData
    }
    return .updated(
      revision: revision ?? "",
      publishedAt: published_at,
      modules: Dictionary(uniqueKeysWithValues: modules.map { ($0.id, $0) })
    )
  }

  public static func validRevision(_ value: String) -> Bool {
    value.utf8.count == 64 && value.utf8.allSatisfy {
      (48...57).contains($0) || (97...102).contains($0)
    }
  }

  static func validModule(_ module: AgentCallModule) -> Bool {
    guard Wire.id(module.id), module.total >= 0, module.calls.count <= 50 else { return false }
    if !module.known {
      return module.total == 0 && module.calls.isEmpty
    }
    guard module.total >= module.calls.count else { return false }
    var seen = Set<String>()
    for call in module.calls {
      guard validCall(call), seen.insert(call.call_id).inserted else { return false }
    }
    return true
  }

  static func validCall(_ call: AgentCallRecord) -> Bool {
    guard Wire.id(call.call_id),
      call.direction == "incoming" || call.direction == "outgoing",
      call.messages.count <= 300
    else { return false }
    if let number = call.number, number.utf8.count > 64 { return false }
    if let provider = call.provider, provider.utf8.count > 64 { return false }
    if let ended = call.ended_at, ended < call.started_at.addingTimeInterval(-60) { return false }
    for message in call.messages {
      guard (message.role == "caller" || message.role == "ai"),
        !message.text.isEmpty, message.text.utf8.count <= 2000
      else { return false }
    }
    return true
  }
}

/// Local presentation cache for synced AI call records, scoped to one Relay + installation + Hub.
public struct AgentCallCache: Codable, Sendable {
  public let relay: String
  public let installation: String
  public let hub: String
  public let revision: String
  public let publishedAt: Date?
  public let modules: [String: AgentCallModule]

  public init(
    relay: String,
    principal: Principal,
    revision: String,
    publishedAt: Date?,
    modules: [String: AgentCallModule]
  ) {
    self.relay = relay
    self.installation = principal.id
    self.hub = principal.hub_id
    self.revision = revision
    self.publishedAt = publishedAt
    self.modules = modules
  }

  public static func restore(_ data: Data, relay: String, principal: Principal) throws -> AgentCallCache {
    guard data.count <= 2_097_152 else { throw PhoneError.invalidData }
    let cache = try Wire.decoder().decode(Self.self, from: data)
    guard cache.relay == relay,
      cache.installation == principal.id,
      cache.hub == principal.hub_id,
      cache.modules.count <= 32,
      cache.modules.keys.allSatisfy(principal.modules.contains),
      cache.modules.values.allSatisfy(AgentCallsResponse.validModule)
    else { throw PhoneError.invalidData }
    return cache
  }
}

/// APNs alert payload delivered when an AI-answered call finishes on the Mac Hub.
public struct AgentCallNotification: Codable, Equatable, Sendable {
  public let id: String
  public let hub_id: String
  public let module_id: String
  public let installation_id: String
  public let call_id: String
  public let number: String?
  public let timestamp: Date

  public static func decode(_ data: Data, principal: Principal) throws -> Self {
    struct Payload: Decodable { let agent_call: AgentCallNotification }
    guard data.count <= 8192 else { throw PhoneError.invalidData }
    let payload = try Wire.decoder().decode(Payload.self, from: data)
    let notice = payload.agent_call
    guard notice.id.utf8.count == 64,
      notice.id.utf8.allSatisfy({ (48...57).contains($0) || (97...102).contains($0) }),
      notice.hub_id == principal.hub_id,
      notice.installation_id == principal.id,
      principal.modules.contains(notice.module_id),
      Wire.id(notice.call_id)
    else { throw PhoneError.denied }
    return notice
  }
}
