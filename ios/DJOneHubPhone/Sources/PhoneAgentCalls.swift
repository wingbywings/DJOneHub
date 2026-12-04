import DJOneHubPhoneCore
import SwiftUI

struct PhoneAgentCallItem: Identifiable, Equatable, Hashable {
  let moduleID: String
  let record: AgentCallRecord

  var id: String { "\(moduleID)::\(record.call_id)" }
  var displayNumber: String {
    let trimmed = record.number?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    return trimmed.isEmpty ? "未知号码" : trimmed
  }
  var dialableNumber: String? {
    guard let raw = record.number else { return nil }
    return PhoneCall.dialNumber(raw)
  }
  var providerTitle: String {
    let trimmed = record.provider?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    return trimmed.isEmpty ? "默认 Provider" : trimmed
  }
  var directionTitle: String { record.isOutgoing ? "AI 外呼" : "AI 接听" }
  var durationTitle: String {
    guard let seconds = record.durationSeconds else { return "通话中" }
    if seconds < 60 { return "\(seconds) 秒" }
    return "\(seconds / 60) 分 \(seconds % 60) 秒"
  }
  var metaSummary: String {
    let provider = (record.provider?.isEmpty == false) ? "AI · \(record.provider!)" : directionTitle
    return "\(provider) · \(durationTitle) · \(record.messages.count) 条转写"
  }

  func previewText(matching query: String) -> String {
    let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
    if !term.isEmpty,
      let match = record.messages.first(where: { $0.text.localizedStandardContains(term) })
    {
      if let range = match.text.range(of: term, options: [.caseInsensitive, .diacriticInsensitive]) {
        let startOffset = match.text.distance(from: match.text.startIndex, to: range.lowerBound)
        if startOffset > 16 {
          let cut = match.text.index(range.lowerBound, offsetBy: -16)
          return "…" + String(match.text[cut...])
        }
      }
      return match.text
    }
    if let last = record.messages.last?.text, !last.isEmpty {
      return last
    }
    return record.isActive ? "正在等待通话内容…" : "本通电话没有识别到有效通话内容"
  }
}

@MainActor
final class PhoneAgentCallStore: ObservableObject {
  static let shared = PhoneAgentCallStore()

  @Published private(set) var modules: [String: AgentCallModule] = [:]
  @Published private(set) var items: [PhoneAgentCallItem] = []
  @Published private(set) var revision = ""
  @Published private(set) var publishedAt: Date?
  @Published private(set) var lastSyncedAt: Date?
  @Published private(set) var syncing = false
  @Published private(set) var statusMessage = ""
  @Published var openedNotification: AgentCallNotification?

  private var owner = ""
  private var principal: Principal?
  private var generation = UUID()
  private var syncTask: Task<Void, Never>?
  private let storageURL: URL?

  init(url: URL? = nil) {
    storageURL = url
  }

  private var file: URL {
    storageURL ?? FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
      .appendingPathComponent("agent-calls.json")
  }

  func item(for id: String) -> PhoneAgentCallItem? {
    items.first { $0.id == id }
  }

  func bind(record: StoredIdentity?) {
    let nextPrincipal = record?.tokens?.principal
    principal = nextPrincipal
    let nextOwner = nextPrincipal.map { (record?.relay ?? "") + "|" + $0.hub_id + "|" + $0.id } ?? ""
    guard nextOwner != owner else { return }
    syncTask?.cancel()
    syncTask = nil
    syncing = false
    generation = UUID()
    owner = nextOwner
    modules = [:]
    items = []
    revision = ""
    publishedAt = nil
    lastSyncedAt = nil
    statusMessage = ""
    openedNotification = nil
    guard let record, let nextPrincipal, FileManager.default.fileExists(atPath: file.path) else { return }
    do {
      let data = try Data(contentsOf: file)
      let restored = try AgentCallCache.restore(data, relay: record.relay, principal: nextPrincipal)
      modules = restored.modules
      revision = restored.revision
      publishedAt = restored.publishedAt
      rebuildItems(allowedModules: nextPrincipal.modules)
    } catch {
      // Corrupt or foreign cache is ignored; next sync will refresh it.
    }
  }

  @discardableResult
  func receiveNotification(_ userInfo: [AnyHashable: Any]) -> AgentCallNotification? {
    guard let principal,
      let data = try? JSONSerialization.data(withJSONObject: userInfo),
      let notice = try? AgentCallNotification.decode(data, principal: principal)
    else { return nil }
    return notice
  }

  func openNotification(_ userInfo: [AnyHashable: Any]) {
    if let notice = receiveNotification(userInfo) {
      openedNotification = notice
    }
  }

  func apply(
    result: AgentCallSyncResult,
    record: StoredIdentity,
    now: Date = Date()
  ) {
    guard let principal = record.tokens?.principal else { return }
    bind(record: record)
    switch result {
    case let .unchanged(rev, published):
      revision = rev
      if let published { publishedAt = published }
      lastSyncedAt = now
      statusMessage = ""
    case let .updated(rev, published, incoming):
      var merged = modules.filter { principal.modules.contains($0.key) }
      for (id, module) in incoming where principal.modules.contains(id) {
        if module.known {
          merged[id] = module
        }
      }
      modules = merged
      revision = rev
      publishedAt = published
      lastSyncedAt = now
      statusMessage = ""
      rebuildItems(allowedModules: principal.modules)
      save(record: record, principal: principal)
    }
  }

  func syncOnce(identity: PhoneIdentity, record: StoredIdentity) async {
    bind(record: record)
    if let existing = syncTask {
      await existing.value
      return
    }
    let current = generation
    let expectedOwner = owner
    let currentRevision = revision
    syncing = true
    let task = Task { [weak self] in
      guard let self else { return }
      defer {
        if self.generation == current {
          self.syncing = false
          self.syncTask = nil
        }
      }
      do {
        let result = try await identity.agentCalls(revision: currentRevision)
        guard !Task.isCancelled, self.generation == current, self.owner == expectedOwner else { return }
        self.apply(result: result, record: record)
      } catch let error as RelayHTTPFailure where error.statusCode == 404 {
        guard !Task.isCancelled, self.generation == current else { return }
        self.statusMessage = "当前 Relay 暂不支持同步 AI 接听记录，请升级服务端"
      } catch PhoneError.unavailable {
        guard !Task.isCancelled, self.generation == current else { return }
        self.statusMessage = self.items.isEmpty ? "Mac 端暂未上报 AI 接听记录，请确认 Hub 已在线" : "Mac 端暂未在线，当前显示本机缓存"
      } catch {
        guard !Task.isCancelled, self.generation == current else { return }
        self.statusMessage = self.items.isEmpty ? "同步 AI 接听记录失败，下拉可重试" : "暂时无法刷新，当前显示本机缓存"
      }
    }
    syncTask = task
    await task.value
  }

  func forget() {
    syncTask?.cancel()
    syncTask = nil
    generation = UUID()
    owner = ""
    principal = nil
    modules = [:]
    items = []
    revision = ""
    publishedAt = nil
    lastSyncedAt = nil
    syncing = false
    statusMessage = ""
    openedNotification = nil
    try? FileManager.default.removeItem(at: file)
  }

  private func rebuildItems(allowedModules: [String]) {
    var combined: [PhoneAgentCallItem] = []
    for id in allowedModules {
      guard let mod = modules[id] else { continue }
      for call in mod.calls {
        combined.append(PhoneAgentCallItem(moduleID: id, record: call))
      }
    }
    combined.sort {
      if $0.record.started_at != $1.record.started_at {
        return $0.record.started_at > $1.record.started_at
      }
      return $0.id > $1.id
    }
    items = combined
  }

  private func save(record: StoredIdentity, principal: Principal) {
    do {
      try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
      let cache = AgentCallCache(
        relay: record.relay,
        principal: principal,
        revision: revision,
        publishedAt: publishedAt,
        modules: modules
      )
      try Wire.encoder().encode(cache)
        .write(to: file, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
      var url = file
      var values = URLResourceValues()
      values.isExcludedFromBackup = true
      try url.setResourceValues(values)
    } catch {}
  }
}

struct PhoneAgentCallDetailView: View {
  let initialItem: PhoneAgentCallItem
  @ObservedObject var runtime: PhoneRuntime
  @ObservedObject var contacts: PhoneContactsStore
  @ObservedObject var store: PhoneAgentCallStore
  var dial: (String, String?) -> Void
  @Environment(\.dismiss) private var dismiss

  private var item: PhoneAgentCallItem {
    store.item(for: initialItem.id) ?? initialItem
  }

  private var callerTitle: String {
    let raw = item.displayNumber
    return raw == "未知号码" ? raw : contacts.name(for: raw)
  }

  var body: some View {
    ZStack {
      AppBackground()
      ScrollView {
        VStack(alignment: .leading, spacing: 14) {
          header
          metaCard
          recordingCard
          transcriptSection
        }
        .padding(.horizontal, PhoneLayout.contentInset)
        .padding(.top, 18)
        .padding(.bottom, 28)
      }
      .scrollIndicators(.hidden)
    }
    .fontDesign(.rounded)
    .foregroundStyle(PhoneTheme.ink)
    .tint(PhoneTheme.violet)
  }

  private var header: some View {
    HStack(alignment: .center, spacing: 12) {
      VStack(alignment: .leading, spacing: 6) {
        Text(callerTitle)
          .font(.title2.weight(.heavy))
          .lineLimit(2)
        HStack(spacing: 8) {
          Text(item.record.isActive ? "通话中" : "已结束")
            .font(.system(size: 11, weight: .bold))
            .foregroundStyle(item.record.isActive ? PhoneTheme.green : PhoneTheme.violet)
            .padding(.horizontal, 10).padding(.vertical, 4)
            .background(item.record.isActive ? PhoneTheme.greenSoft : PhoneTheme.violetSoft, in: Capsule())
          Text(runtime.moduleName(for: item.moduleID))
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(PhoneTheme.secondary)
            .lineLimit(1)
        }
      }
      Spacer(minLength: 8)
      if let number = item.dialableNumber {
        RoundIconButton(
          icon: "phone.fill",
          label: "回拨\(callerTitle)",
          color: PhoneTheme.green,
          background: PhoneTheme.greenSoft,
          size: 42
        ) {
          dismiss()
          dial(number, item.moduleID)
        }
      }
      RoundIconButton(
        icon: "xmark",
        label: "关闭",
        color: PhoneTheme.secondary,
        background: .white.opacity(0.65),
        size: 40
      ) {
        dismiss()
      }
    }
  }

  private var metaCard: some View {
    VStack(spacing: 12) {
      HStack(alignment: .top, spacing: 12) {
        metaCell("开始时间", item.record.started_at.formatted(.dateTime.year().month().day().hour().minute()))
        metaCell("通话时长", item.durationTitle)
      }
      Divider().overlay(.white.opacity(0.6))
      HStack(alignment: .top, spacing: 12) {
        metaCell("AI Provider", item.providerTitle)
        metaCell("通话方向", item.directionTitle)
      }
    }
    .padding(16)
    .frame(maxWidth: .infinity, alignment: .leading)
    .phoneGlass(radius: 20)
  }

  private func metaCell(_ label: String, _ value: String) -> some View {
    VStack(alignment: .leading, spacing: 4) {
      Text(label).font(.system(size: 11, weight: .semibold)).foregroundStyle(PhoneTheme.secondary)
      Text(value).font(.system(size: 14, weight: .bold)).foregroundStyle(PhoneTheme.ink)
    }
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  private var recordingCard: some View {
    HStack(spacing: 12) {
      Image(systemName: item.record.recording_available ? "waveform" : "waveform.slash")
        .font(.system(size: 18, weight: .semibold))
        .foregroundStyle(item.record.recording_available ? PhoneTheme.violet : PhoneTheme.muted)
        .frame(width: 38, height: 38)
        .background(
          (item.record.recording_available ? PhoneTheme.violetSoft : .white.opacity(0.5)),
          in: RoundedRectangle(cornerRadius: 12)
        )
      VStack(alignment: .leading, spacing: 3) {
        Text("通话录音")
          .font(.system(size: 14, weight: .bold))
        Text(
          item.record.recording_available
            ? "Mac 端已保存完整录音，请在 Mac Web 管理页播放或下载"
            : (item.record.isActive ? "通话结束后将在 Mac 端保存完整录音" : "Mac 端未生成录音或录音已被移除")
        )
        .font(.system(size: 12))
        .foregroundStyle(PhoneTheme.secondary)
        .fixedSize(horizontal: false, vertical: true)
      }
      Spacer(minLength: 0)
    }
    .padding(14)
    .phoneGlass(radius: 18)
  }

  private var transcriptSection: some View {
    VStack(alignment: .leading, spacing: 10) {
      HStack {
        SectionCaption(title: "通话转写")
        Spacer()
        Text("\(item.record.messages.count) 条")
          .font(.system(size: 12, weight: .semibold))
          .foregroundStyle(PhoneTheme.secondary)
          .padding(.top, 8)
      }
      if item.record.messages.isEmpty {
        EmptyPhoneState(
          icon: "text.bubble",
          title: item.record.isActive ? "正在等待双方通话内容…" : "暂无有效转写内容",
          message: item.record.isActive ? "AI 接听产生的转写会自动同步到这里" : "本通电话没有识别到有效通话内容"
        )
      } else {
        VStack(spacing: 10) {
          ForEach(Array(item.record.messages.enumerated()), id: \.offset) { _, message in
            transcriptRow(message)
          }
        }
        if item.record.truncated == true {
          Text("为控制同步体积，较长转写已截断；完整内容请在 Mac Web 管理页查看。")
            .font(.caption)
            .foregroundStyle(PhoneTheme.secondary)
            .padding(.top, 4)
        }
      }
    }
  }

  private func transcriptRow(_ message: AgentCallMessage) -> some View {
    let isAI = message.role == "ai"
    return VStack(alignment: .leading, spacing: 6) {
      HStack(spacing: 6) {
        Text(isAI ? "AI" : "来电方")
          .font(.system(size: 11, weight: .bold))
          .foregroundStyle(isAI ? PhoneTheme.violet : PhoneTheme.green)
          .padding(.horizontal, 8).padding(.vertical, 3)
          .background(isAI ? PhoneTheme.violetSoft : PhoneTheme.greenSoft, in: Capsule())
        Spacer()
        Text(message.at, format: .dateTime.hour().minute().second())
          .font(.system(size: 11))
          .foregroundStyle(PhoneTheme.muted)
      }
      Text(message.text)
        .font(.system(size: 15))
        .foregroundStyle(PhoneTheme.ink)
        .fixedSize(horizontal: false, vertical: true)
        .textSelection(.enabled)
    }
    .padding(14)
    .frame(maxWidth: .infinity, alignment: .leading)
    .phoneGlass(radius: 18, strong: isAI)
  }
}
