import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

const monitorSource = readFileSync(
  new URL('../acu-channel-monitor.tsx', import.meta.url),
  'utf8'
)
const routerSource = readFileSync(
  new URL('../../../../../../router/api-router.go', import.meta.url),
  'utf8'
)
const usageApiSource = readFileSync(
  new URL('../../api.ts', import.meta.url),
  'utf8'
)

test('supplier balance reads and writes are restricted to root, with tab-local polling', () => {
  assert.equal(
    [
      ...routerSource.matchAll(
        /logRoute\.(GET|PUT)\("\/acu-channel-monitor\/supplier-balances", middleware\.RootAuth\(\)/g
      ),
    ].length,
    2
  )
  assert.match(
    routerSource,
    /logRoute\.GET\("\/acu-channel-monitor\/supplier-user-charges", middleware\.RootAuth\(\)/
  )
  assert.match(monitorSource, /\{isRoot && \(\s*<TabsTrigger value='suppliers'/)
  assert.match(
    monitorSource,
    /activeTab === 'suppliers' && \([\s\S]{0,180}<ACUSupplierBalances/
  )
  assert.match(monitorSource, /enabled: activeTab !== 'suppliers'/)
})
const timelineSource = readFileSync(
  new URL('../acu-work-timeline.tsx', import.meta.url),
  'utf8'
)
const profileManagerSource = readFileSync(
  new URL('../acu-execution-profile-manager.tsx', import.meta.url),
  'utf8'
)
const quickAddSource = readFileSync(
  new URL('../acu-provider-quick-add.tsx', import.meta.url),
  'utf8'
)
const probePanelSource = readFileSync(
  new URL('../acu-probe-result-panel.tsx', import.meta.url),
  'utf8'
)
const sidebarSource = readFileSync(
  new URL('../../../../hooks/use-sidebar-data.ts', import.meta.url),
  'utf8'
)
const routeSource = readFileSync(
  new URL(
    '../../../../routes/_authenticated/usage-logs/$section.tsx',
    import.meta.url
  ),
  'utf8'
)

test('authenticated users can open Supply Monitor while other diagnostic sections remain admin-only', () => {
  assert.doesNotMatch(
    sidebarSource,
    /title: t\('Supply Monitor'\)[\s\S]{0,160}requiredRole: ROLE\.ADMIN/
  )
  assert.match(
    sidebarSource,
    /title: t\('Async Tasks'\)[\s\S]{0,220}requiredRole: ROLE\.ADMIN/
  )
  assert.match(
    routeSource,
    /\['drawing', 'task'\][\s\S]{0,260}role[\s\S]{0,120}ROLE\.ADMIN/
  )
})

test('timeline does not call the admin-only supply monitor endpoint', () => {
  assert.doesNotMatch(timelineSource, /getACUChannelMonitor/)
  assert.match(timelineSource, /getACUWorkTimeline/)
})

test('root Router configuration is lazy and keeps saved state separate from drafts', () => {
  assert.match(monitorSource, /useState<MonitorTab>\('overview'\)/)
  assert.match(monitorSource, /\{isRoot && \([\s\S]{0,160}value='routing'/)
  assert.match(monitorSource, /activeTab === 'routing'/)
  assert.match(monitorSource, /const savedPolicy = policyQuery\.data/)
  assert.match(monitorSource, /const savedUtilityConfig = utilityQuery\.data/)
  assert.match(monitorSource, /const \[policyDraft, setPolicyDraft\]/)
  assert.match(monitorSource, /const \[utilityDraft, setUtilityDraft\]/)
  assert.match(monitorSource, /structuredClone\(savedPolicy\)/)
  assert.match(monitorSource, /structuredClone\(savedUtilityConfig\)/)
})

test('global Profile routing controls are admin-visible while Probe actions remain Root-only', () => {
  assert.match(
    monitorSource,
    /const globalProfileActions =\s*isAdmin && adminConfigScope === 'global'[\s\S]{0,260}globalRoutingPolicyQuery/
  )
  assert.match(monitorSource, /const profileActions = isRoot/)
  assert.match(monitorSource, /enabled: isAdmin/)
  assert.match(monitorSource, /probeACUExecutionProfileById/)
  assert.match(
    usageApiSource,
    /probeACUExecutionProfileById[\s\S]{0,360}executionProfileId,\s*protocol/
  )
  assert.match(
    usageApiSource,
    /api\.post\('\/api\/log\/acu-execution-profiles\/probe',\s*\{\s*executionProfileId,\s*protocol/
  )
  assert.match(
    monitorSource,
    /queryKey: \['acu-global-routing-policy'\][\s\S]{0,220}queryKey: \['acu-channel-monitor'\]/
  )
  assert.match(monitorSource, /overviewLayout === 'channel'/)
  assert.match(monitorSource, /overviewLayout === 'model'/)
  assert.match(
    monitorSource,
    /queryKey: \[[\s\S]{0,180}'acu-channel-monitor-detail'[\s\S]{0,180}probeRange/
  )
  assert.match(
    usageApiSource,
    /new URLSearchParams\(\{\s*range,\s*supplyStrategy,\s*scenario,\s*probeRange,\s*protocol,\s*\}\)/
  )
  assert.match(monitorSource, /showDiagnostics=\{isAdmin\}/)
  assert.match(monitorSource, /globalProfileActions=\{globalProfileActions\}/)
  assert.match(
    routerSource,
    /adminOptionRoute\.Use\(middleware\.AdminAuth\(\)\)\s*\{[^}]*adminOptionRoute\.PUT\("\/acu-routing-policy\/profile"/
  )
  assert.match(routerSource, /optionRoute\.Use\(middleware\.RootAuth\(\)\)/)
  assert.match(
    routerSource,
    /optionRoute\.PUT\("\/acu-routing-policy", controller\.UpdateACUGlobalRoutingPolicy\)/
  )
})

test('monitor hides request size controls and keeps the default pricing scenario', () => {
  assert.doesNotMatch(monitorSource, /t\('Request size'\)/)
  assert.doesNotMatch(monitorSource, /setScenario/)
  assert.match(monitorSource, /getACUChannelMonitor\([\s\S]{0,100}'standard'/)
})

test('admin gets global scope and model layout by default', () => {
  assert.doesNotMatch(monitorSource, /isAdmin \? 'channel' : 'model'/)
  assert.match(monitorSource, /overviewLayout[\s\S]{0,10}'model'/)
  assert.match(monitorSource, /adminConfigScope[\s\S]{0,10}isAdmin \? 'global' : 'key'/)
  assert.match(monitorSource, /aria-label=\{t\('Protocol'\)\}/)
  assert.match(monitorSource, /setProtocol\(value\)/)
  assert.match(monitorSource, /t\('By channel'\)/)
  assert.match(monitorSource, /t\('By model'\)/)
  assert.match(monitorSource, /\{isAdmin && \([\s\S]{0,160}t\('Time range'\)\)/)
  assert.match(monitorSource, /<ACUModelHealthCard/)
})


test('admin gets global scope and model layout by default', () => {
  assert.doesNotMatch(monitorSource, /isAdmin \? 'channel' : 'model'/)
  assert.match(monitorSource, /overviewLayout[\s\S]{0,10}'model'/)
  assert.match(monitorSource, /adminConfigScope[\s\S]{0,10}isAdmin \? 'global' : 'key'/)
  assert.match(monitorSource, /aria-label=\{t\('Protocol'\)\}/)
  assert.match(monitorSource, /setProtocol\(value\)/)
  assert.match(monitorSource, /t\('By channel'\)/)
  assert.match(monitorSource, /t\('By model'\)/)
  assert.match(monitorSource, /\{isAdmin && \([\s\S]{0,160}t\('Time range'\)/)
  assert.match(monitorSource, /<ACUModelHealthCard/)
})

test('ordinary users get only the anonymous Model Overview presentation', () => {
  assert.match(monitorSource, /isAdmin \? 'channel' : 'model'/)
  assert.match(monitorSource, /aria-label=\{t\('Protocol'\)\}/)
  assert.match(monitorSource, /setProtocol\(value\)/)
  assert.match(monitorSource, /t\('By channel'\)/)
  assert.match(monitorSource, /t\('By model'\)/)
  assert.match(monitorSource, /\{isAdmin && \([\s\S]{0,160}t\('Time range'\)/)
  assert.match(monitorSource, /<ACUModelHealthCard/)
  assert.match(
    readFileSync(
      new URL('../acu-model-health-card.tsx', import.meta.url),
      'utf8'
    ),
    /publicChannelAlias\(profile\.provider,\s*profile\.channel\)/
  )
})

test('router configuration refetches saved state after success or partial failure', () => {
  assert.match(monitorSource, /const refetchSavedConfiguration = async \(\) =>/)
  assert.match(
    monitorSource,
    /onSuccess: async \(\) => \{[\s\S]{0,180}await refetchSavedConfiguration\(\)/
  )
  assert.match(
    monitorSource,
    /onError: async \(error\) => \{[\s\S]{0,220}await refetchSavedConfiguration\(\)/
  )
  assert.match(
    monitorSource,
    /ACU Router configuration partially updated; current server configuration reloaded/
  )
})

test('global configuration controls models while Profile availability comes from the database', () => {
  assert.match(monitorSource, /function buildAvailableModelEntries/)
  assert.match(monitorSource, /const availableModelEntries = useMemo/)
  assert.match(monitorSource, /const changeModelAccess = \(/)
  assert.match(
    monitorSource,
    /modelPolicy: autoModelIds\.length \? 'custom_allowlist' : 'explicit_only'/
  )
  assert.doesNotMatch(monitorSource, /profilePolicy/)
  assert.doesNotMatch(monitorSource, /allowedProfileIds/)
})

test('saved routing scope no longer carries a second Profile allowlist', () => {
  assert.doesNotMatch(monitorSource, /savedPolicy\.profilePolicy/)
  assert.doesNotMatch(monitorSource, /savedPolicy\.allowedProfileIds/)
})

test('root execution profile manager saves immediately without Router apply', () => {
  assert.match(monitorSource, /<ACUExecutionProfileManager \/>/)
  assert.match(profileManagerSource, /createACUExecutionProfile/)
  assert.match(profileManagerSource, /updateACUExecutionProfile/)
  assert.match(
    profileManagerSource,
    /probeACUExecutionProfile\(draft, probeProtocol\)/
  )
  assert.doesNotMatch(profileManagerSource, /applyACUExecutionProfiles/)
  assert.match(profileManagerSource, /Changes take effect immediately/)
  assert.doesNotMatch(profileManagerSource, /recentSuccessRate/)
  assert.doesNotMatch(profileManagerSource, /observedLatency/)
  assert.doesNotMatch(profileManagerSource, /actualModelVerified/)
})

test('root execution profile manager exposes Quick Add without leaking advanced runtime fields', () => {
  assert.match(profileManagerSource, /<ACUProviderQuickAdd \/>/)
  assert.match(quickAddSource, /quickAddACUProviderDiscover/)
  assert.match(quickAddSource, /quickAddACUProviderProbe/)
  assert.match(quickAddSource, /quickAddACUProviderSave/)
  assert.match(quickAddSource, /models\.map/)
  assert.match(probePanelSource, /Actual platform debit/)
  assert.match(quickAddSource, /const defaultProtocols = PROTOCOLS\.filter/)
  assert.match(
    quickAddSource,
    /observedBillingMultiplier:\s*pair\.model\.observedBillingMultiplier/
  )
  assert.match(probePanelSource, /Cache creation tokens/)
  assert.match(profileManagerSource, /inputTokenAccountingMode/)
  assert.match(probePanelSource, /Input accounting/)
  assert.match(probePanelSource, /Estimated platform debit/)
  assert.match(probePanelSource, /estimatedPlatformDebit \/ creditsPerCny/)
  assert.match(quickAddSource, /existingProviderEconomics/)
  assert.doesNotMatch(quickAddSource, /apiKeyEnv/)
  assert.doesNotMatch(quickAddSource, /recentSuccessRate/)
})
