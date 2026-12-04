import DJOneHubPhoneCore
import SwiftUI

extension CallHistory.Entry {
  var isMissed: Bool { !outgoing && connected == nil && ended != nil && result != "已拒接" }
  var isUnanswered: Bool { connected == nil && ended != nil }
  var summary: String {
    let direction = outgoing ? "呼出" : "呼入"
    guard ended != nil else { return "\(direction) · 通话进行中" }
    let result = result ?? "通话已结束"
    guard connected != nil else { return "\(direction) · \(result)" }
    let duration = duration < 60 ? "\(duration) 秒" : "\(duration / 60) 分 \(duration % 60) 秒"
    return "\(direction) · \(result) · \(duration)"
  }
}

struct PhoneRecentsView: View {
  private enum Filter: String, CaseIterable {
    case all = "全部"
    case missed = "未接"
    case agent = "AI 接听"
  }

  @ObservedObject var runtime: PhoneRuntime
  @ObservedObject var contacts: PhoneContactsStore
  @ObservedObject private var agentStore = PhoneAgentCallStore.shared
  var clear: () -> Void
  var dial: (String, String?) -> Void
  var openContacts: (() -> Void)? = nil

  @AppStorage("phoneAppearance") private var appearance = PhoneAppearance.light.rawValue
  @State private var filter: Filter = .all
  @State private var agentQuery = ""
  @State private var agentModuleFilter = ""
  @State private var visibleAgentLimit = 20
  @State private var selectedAgentCall: PhoneAgentCallItem?

  private var groups: [(date: Date, entries: [CallHistory.Entry])] {
    let missedOnly = filter == .missed
    let entries = runtime.history.entries.filter { !missedOnly || $0.isMissed }
    return Dictionary(grouping: entries) { Calendar.current.startOfDay(for: $0.started) }
      .map { (date: $0.key, entries: $0.value.sorted { $0.started > $1.started }) }
      .sorted { $0.date > $1.date }
  }

  private var filteredAgentItems: [PhoneAgentCallItem] {
    let term = agentQuery.trimmingCharacters(in: .whitespacesAndNewlines)
    return agentStore.items.filter { item in
      if !agentModuleFilter.isEmpty && item.moduleID != agentModuleFilter {
        return false
      }
      guard !term.isEmpty else { return true }
      let contactName = item.displayNumber == "未知号码" ? "" : contacts.name(for: item.displayNumber)
      let fields = [
        item.displayNumber,
        contactName,
        item.providerTitle,
        item.moduleID,
        runtime.moduleName(for: item.moduleID),
      ]
      if fields.contains(where: { $0.localizedStandardContains(term) }) {
        return true
      }
      return item.record.messages.contains { $0.text.localizedStandardContains(term) }
    }
  }

  private var visibleAgentItems: [PhoneAgentCallItem] {
    Array(filteredAgentItems.prefix(visibleAgentLimit))
  }

  private var agentGroups: [(date: Date, items: [PhoneAgentCallItem])] {
    Dictionary(grouping: visibleAgentItems) { Calendar.current.startOfDay(for: $0.record.started_at) }
      .map { (date: $0.key, items: $0.value) }
      .sorted { $0.date > $1.date }
  }

  private var subtitle: String {
    guard filter == .agent else { return "仅保存在此 iPhone" }
    if agentStore.syncing { return "正在同步 Mac 端 AI 接听记录…" }
    if let synced = agentStore.lastSyncedAt {
      return "同步自 Mac · \(synced.formatted(.dateTime.hour().minute()))"
    }
    return "同步自 Mac 端 AI 接听记录"
  }

  var body: some View {
    List {
      Group {
        HStack(alignment: .top, spacing: 10) {
          PageHeading(title: "通话记录", subtitle: subtitle)
          if filter == .agent {
            RoundIconButton(
              icon: "arrow.clockwise",
              label: "刷新 AI 接听记录",
              color: PhoneTheme.violet,
              background: PhoneTheme.violetSoft,
              size: 40
            ) {
              Task { await runtime.refreshAgentCalls() }
            }
            .disabled(agentStore.syncing || !runtime.paired)
            .padding(.top, 14)
          }
          if let openContacts {
            RoundIconButton(icon: "person", label: "联系人", size: 40, action: openContacts)
              .padding(.top, 14)
          }
        }
        HStack(spacing: 4) {
          ForEach(Filter.allCases, id: \.self) { option in
            filterButton(option)
          }
        }.padding(4).phoneGlass(radius: 30)

        if filter == .agent {
          agentSection
        } else {
          localHistorySection
        }
      }.listRowInsets(PhoneLayout.listRowInsets)
        .listRowSeparator(.hidden)
        .listRowBackground(Color.clear)
    }.listStyle(.plain).scrollContentBackground(.hidden).scrollIndicators(.hidden)
      .scrollDismissesKeyboard(.interactively)
      .refreshable {
        if filter == .agent {
          await runtime.refreshAgentCalls()
        }
      }
      .task(id: filter) {
        if filter == .agent && runtime.paired {
          await runtime.refreshAgentCalls()
        }
      }
      .onChange(of: agentStore.openedNotification, initial: true) { _, notice in
        guard let notice else { return }
        filter = .agent
        agentQuery = ""
        agentModuleFilter = ""
        visibleAgentLimit = 20
        let targetID = "\(notice.module_id)::\(notice.call_id)"
        if let item = agentStore.item(for: targetID) {
          selectedAgentCall = item
          agentStore.openedNotification = nil
          return
        }
        let wasSyncing = agentStore.syncing
        Task {
          await runtime.refreshAgentCalls()
          if agentStore.item(for: targetID) == nil && wasSyncing {
            await runtime.refreshAgentCalls()
          }
          if agentStore.openedNotification == notice, let item = agentStore.item(for: targetID) {
            selectedAgentCall = item
            agentStore.openedNotification = nil
          }
        }
      }
      .onChange(of: agentStore.items) { _, _ in
        guard filter == .agent, let notice = agentStore.openedNotification else { return }
        let targetID = "\(notice.module_id)::\(notice.call_id)"
        if let item = agentStore.item(for: targetID) {
          selectedAgentCall = item
          agentStore.openedNotification = nil
        }
      }
      .onChange(of: runtime.modules) { _, modules in
        if !agentModuleFilter.isEmpty && !modules.contains(agentModuleFilter) {
          agentModuleFilter = ""
        }
      }
      .sheet(item: $selectedAgentCall) { item in
        PhoneAgentCallDetailView(
          initialItem: item,
          runtime: runtime,
          contacts: contacts,
          store: agentStore,
          dial: dial
        )
        .phonePreferredColorScheme(appearance)
      }
  }

  private func filterButton(_ option: Filter) -> some View {
    Button {
      filter = option
      if option == .agent {
        visibleAgentLimit = 20
      } else {
        agentStore.openedNotification = nil
      }
    } label: {
      Text(option.rawValue)
        .font(.system(size: 14, weight: .bold))
        .lineLimit(1).minimumScaleFactor(0.85)
        .frame(maxWidth: .infinity).padding(.vertical, 10)
        .background(filter == option ? .white : .clear, in: Capsule())
        .foregroundStyle(filter == option ? PhoneTheme.ink : PhoneTheme.secondary)
    }.buttonStyle(PhonePressStyle()).accessibilityAddTraits(filter == option ? [.isSelected] : [])
  }

  @ViewBuilder private var localHistorySection: some View {
    if groups.isEmpty {
      EmptyPhoneState(
        icon: "clock",
        title: filter == .missed ? "没有未接来电" : "暂无通话记录",
        message: filter == .missed ? "未接来电会显示在这里" : "拨出或接听后，记录会出现在这里",
        actionTitle: openContacts == nil ? nil : "查看联系人",
        action: openContacts
      )
    }
    ForEach(groups, id: \.date) { group in
      SectionCaption(title: dayTitle(group.date))
      ForEach(group.entries) { entry in recentRow(entry) }
    }
    if !runtime.historyError.isEmpty {
      Text(runtime.historyError).font(.caption).foregroundStyle(PhoneTheme.red)
    }
    if runtime.history.entries.contains(where: { $0.ended != nil }) || !runtime.historyError.isEmpty {
      Button(action: clear) {
        Label("清除已结束的通话记录", systemImage: "trash")
          .font(.system(size: 15, weight: .bold)).foregroundStyle(PhoneTheme.red)
          .frame(maxWidth: .infinity).padding(.vertical, 15).background(PhoneTheme.redSoft, in: Capsule())
      }.buttonStyle(PhonePressStyle()).padding(.top, 12)
    }
  }

  @ViewBuilder private var agentSection: some View {
    HStack {
      Image(systemName: "magnifyingglass").foregroundStyle(PhoneTheme.secondary)
      TextField(
        "搜索号码、转写或线路",
        text: Binding(
          get: { agentQuery },
          set: { agentQuery = $0; visibleAgentLimit = 20 }
        )
      )
      .textInputAutocapitalization(.never).autocorrectionDisabled()
      .submitLabel(.search)
      if !agentQuery.isEmpty {
        Button {
          agentQuery = ""
          visibleAgentLimit = 20
        } label: {
          Image(systemName: "xmark.circle.fill")
        }
        .accessibilityLabel("清除搜索").buttonStyle(.borderless)
      }
    }.padding(12).phoneGlass(radius: 14)

    if runtime.modules.count > 1 {
      ScrollView(.horizontal, showsIndicators: false) {
        HStack(spacing: 8) {
          moduleFilterChip(title: "全部线路", moduleID: "")
          ForEach(runtime.modules, id: \.self) { id in
            moduleFilterChip(title: runtime.moduleName(for: id), moduleID: id)
          }
        }.padding(.vertical, 2)
      }
    }

    if !agentStore.statusMessage.isEmpty {
      Text(agentStore.statusMessage)
        .font(.caption)
        .foregroundStyle(PhoneTheme.secondary)
    }

    if !runtime.paired {
      EmptyPhoneState(
        icon: "sparkles",
        title: "尚未配对 Hub",
        message: "配对 Mac 端 DJOneHub 后，AI 接听记录与对话转写会自动同步到这里"
      )
    } else if filteredAgentItems.isEmpty {
      let searching = !agentQuery.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !agentModuleFilter.isEmpty
      EmptyPhoneState(
        icon: searching ? "magnifyingglass" : "sparkles",
        title: searching ? "没有匹配的 AI 接听记录" : "暂无 AI 接听记录",
        message: searching
          ? "试试其他电话号码、转写关键词或线路"
          : "当 Mac 端开启 AI 接听并处理来电后，通话记录与转写会自动同步到这里",
        actionTitle: searching ? nil : "立即刷新",
        action: searching ? nil : { Task { await runtime.refreshAgentCalls() } }
      )
    } else {
      ForEach(agentGroups, id: \.date) { group in
        SectionCaption(title: dayTitle(group.date))
        ForEach(group.items) { item in
          agentRow(item)
        }
      }
      if visibleAgentLimit < filteredAgentItems.count {
        Button {
          visibleAgentLimit += 20
        } label: {
          Text("加载更多")
            .font(.system(size: 14, weight: .semibold)).foregroundStyle(PhoneTheme.violet)
            .frame(maxWidth: .infinity).padding(.vertical, 12)
            .background(PhoneTheme.violetSoft, in: Capsule())
        }.buttonStyle(PhonePressStyle()).padding(.vertical, 4)
        Text("已显示 \(min(visibleAgentLimit, filteredAgentItems.count)) / \(filteredAgentItems.count) 通")
          .font(.caption).foregroundStyle(PhoneTheme.secondary).frame(maxWidth: .infinity)
      } else {
        Text("共 \(filteredAgentItems.count) 通 AI 接听记录 · 原始录音保留在 Mac 端")
          .font(.caption).foregroundStyle(PhoneTheme.secondary)
          .frame(maxWidth: .infinity).padding(.vertical, 6)
      }
    }
  }

  private func moduleFilterChip(title: String, moduleID: String) -> some View {
    let selected = agentModuleFilter == moduleID
    return Button {
      agentModuleFilter = moduleID
      visibleAgentLimit = 20
    } label: {
      Text(title)
        .font(.system(size: 12, weight: .bold))
        .foregroundStyle(selected ? .white : PhoneTheme.secondary)
        .padding(.horizontal, 12).padding(.vertical, 7)
        .background(selected ? PhoneTheme.violet : .white.opacity(0.65), in: Capsule())
    }.buttonStyle(PhonePressStyle())
      .accessibilityAddTraits(selected ? [.isSelected] : [])
  }

  private func agentRow(_ item: PhoneAgentCallItem) -> some View {
    let active = item.record.isActive
    let accent = active ? PhoneTheme.green : PhoneTheme.violet
    let soft = active ? PhoneTheme.greenSoft : PhoneTheme.violetSoft
    let callerTitle = item.displayNumber == "未知号码" ? item.displayNumber : contacts.name(for: item.displayNumber)
    return Button {
      agentStore.openedNotification = nil
      selectedAgentCall = item
    } label: {
      HStack(alignment: .top, spacing: 12) {
        Image(systemName: active ? "waveform" : "sparkles")
          .font(.system(size: 18, weight: .semibold)).foregroundStyle(accent)
          .frame(width: 42, height: 42)
          .background(soft, in: RoundedRectangle(cornerRadius: 14))
        VStack(alignment: .leading, spacing: 5) {
          HStack(spacing: 6) {
            Text(callerTitle)
              .font(.system(size: 16, weight: .bold))
              .foregroundStyle(PhoneTheme.ink)
              .lineLimit(1)
            if active {
              Text("通话中")
                .font(.system(size: 10, weight: .bold))
                .foregroundStyle(PhoneTheme.green)
                .padding(.horizontal, 7).padding(.vertical, 2)
                .background(PhoneTheme.greenSoft, in: Capsule())
            }
          }
          HStack(spacing: 6) {
            Text(runtime.moduleName(for: item.moduleID))
              .font(.system(size: 10, weight: .semibold)).foregroundStyle(PhoneTheme.violet)
              .lineLimit(1).padding(.horizontal, 8).padding(.vertical, 3)
              .background(PhoneTheme.violetSoft, in: Capsule())
            if item.record.recording_available {
              Image(systemName: "waveform")
                .font(.system(size: 10, weight: .semibold))
                .foregroundStyle(PhoneTheme.muted)
                .accessibilityLabel("Mac 端有录音")
            }
          }
          Text(item.metaSummary)
            .font(.system(size: 12)).foregroundStyle(PhoneTheme.secondary)
            .lineLimit(1)
          Text(item.previewText(matching: agentQuery))
            .font(.system(size: 13)).foregroundStyle(PhoneTheme.ink.opacity(0.82))
            .lineLimit(2)
            .fixedSize(horizontal: false, vertical: true)
        }.frame(maxWidth: .infinity, alignment: .leading)
        VStack(alignment: .trailing, spacing: 10) {
          Text(item.record.started_at, format: .dateTime.hour().minute())
            .font(.system(size: 12)).foregroundStyle(PhoneTheme.secondary)
          Image(systemName: "chevron.right")
            .font(.system(size: 12, weight: .semibold))
            .foregroundStyle(PhoneTheme.muted)
        }
      }.padding(14).phoneGlass(radius: 20)
    }.buttonStyle(PhonePressStyle())
      .accessibilityLabel("查看 \(callerTitle) 的 AI 接听记录")
  }

  private func recentRow(_ entry: CallHistory.Entry) -> some View {
    let color = entry.isMissed ? PhoneTheme.red : entry.isUnanswered && entry.outgoing ? PhoneTheme.amber
      : entry.outgoing ? PhoneTheme.green : PhoneTheme.violet
    return HStack(spacing: 12) {
      Image(systemName: entry.outgoing ? "arrow.up.right" : "arrow.down.left")
        .font(.system(size: 19, weight: .semibold)).foregroundStyle(color).frame(width: 42, height: 42)
        .background(color.opacity(0.1), in: RoundedRectangle(cornerRadius: 14))
      VStack(alignment: .leading, spacing: 5) {
        Text(contacts.name(for: entry.display)).font(.system(size: 16, weight: .bold))
          .foregroundStyle(entry.isMissed ? PhoneTheme.red : PhoneTheme.ink).lineLimit(1)
        Text(runtime.moduleName(for: entry.module)).font(.system(size: 10, weight: .semibold)).foregroundStyle(PhoneTheme.violet)
          .lineLimit(1).padding(.horizontal, 8).padding(.vertical, 3).background(PhoneTheme.violetSoft, in: Capsule())
        Text(entry.summary).font(.system(size: 12)).foregroundStyle(PhoneTheme.secondary).fixedSize(horizontal: false, vertical: true)
      }.frame(maxWidth: .infinity, alignment: .leading)
      VStack(spacing: 7) {
        Text(entry.started, format: .dateTime.hour().minute()).font(.system(size: 12)).foregroundStyle(PhoneTheme.secondary)
        RoundIconButton(icon: "phone.fill", label: "回拨\(contacts.name(for: entry.display))", color: PhoneTheme.green,
                        background: PhoneTheme.greenSoft) { dial(entry.display, entry.module) }
          .disabled(PhoneCall.dialNumber(entry.display) == nil || entry.ended == nil)
      }
    }.padding(14).phoneGlass(radius: 20)
      .swipeActions(edge: .trailing, allowsFullSwipe: true) {
        if entry.ended != nil {
          Button("删除", systemImage: "trash", role: .destructive) { runtime.deleteHistory(entry.id) }
        }
      }
  }

  private func dayTitle(_ date: Date) -> String {
    if Calendar.current.isDateInToday(date) { return "今天" }
    if Calendar.current.isDateInYesterday(date) { return "昨天" }
    return date.formatted(.dateTime.year().month().day())
  }
}
