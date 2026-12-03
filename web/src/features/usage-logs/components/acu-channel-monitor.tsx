import {
  useMutation,
  useMutationState,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import {
  Activity,
  AlertCircle,
  Clock3,
  HeartPulse,
  Network,
  Search,
  ShieldCheck,
  Table2,
  X,
  RefreshCw,
} from 'lucide-react'
import { lazy, Suspense, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { getApiKeys } from '@/features/keys/api'
import type { ApiKey } from '@/features/keys/types'
import { useIsAdmin } from '@/hooks/use-admin'
import { formatMultiplier } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  getACUChannelMonitor,
  getACUMonitorProbeSummary,
  getACUGlobalRoutingPolicy,
  getACURoutingUtilityConfig,
  getACUTokenProfileRouting,
  runACUProfileGpttesticu,
  runACUProfileVeridrop,
  probeACUExecutionProfileById,
  reconcileACUExecutionProfileCalibration,
  updateACUGlobalProfileRouting,
  updateACUGlobalRoutingPolicy,
  updateACUProfilePublicNote,
  updateACURoutingUtilityConfig,
  updateACUTokenProfileRouting,
  pauseACUChannel,
  type ACUChannelMonitorProfile,
  type ACUExecutionProfileProbeResult,
  type ACUVeridropResult,
  type ACUModelPoolEntry,
  type ACUProbeHistoryRow,
  type ACUMonitorRange,
  type ACUProbeTimelineRange,
  type ACUSupplyStrategy,
  type ACUGlobalRoutingPolicy,
  type ACURoutingUtilityConfig,
} from '../api'
import { formatListDecimal } from '../lib/decimal-format'
import { ACUChannelHealthCard } from './acu-channel-health-card'
import { groupACUChannels, groupACUModels } from './acu-channel-health-model'
import { ACUChannelHistory } from './acu-channel-history'
import { DifficultyWeightEditor } from './acu-difficulty-weight-editor'
import { ACUExecutionProfileManager } from './acu-execution-profile-manager'
import {
  modelAccessFor,
  updateGlobalModelAccess,
  type ACUModelAccess,
} from './acu-global-routing-policy'
import { ACUModelHealthCard } from './acu-model-health-card'
import {
  filterProfilesByProtocol,
  monitorReason,
  monitorProfileEligible,
  monitorStateLabel,
  protocolCompactLabel,
  protocolLabel,
  sortMonitorChannels,
  sortMonitorModels,
  sortMonitorProfiles,
  summarizeMonitorProfiles,
  type ACUMonitorProtocol,
  type ACUMonitorSort,
} from './acu-monitor-presentation'
import { ACUMonitorQuickCalibration } from './acu-monitor-quick-calibration'
import { buildProbeBars } from './acu-probe-bar-model'
import { ACUProfileProbeInspector } from './acu-profile-probe-inspector'
import { ACUVeridropInspector } from './acu-veridrop-inspector'

const MONITOR_REFRESH_MS = 15_000
const ACUSupplierBalances = lazy(() =>
  import('./acu-supplier-balances').then(({ ACUSupplierBalances }) => ({
    default: ACUSupplierBalances,
  }))
)
const ACURetailPricing = lazy(() =>
  import('@/features/system-settings/billing/acu-retail-pricing').then(
    ({ ACURetailPricing }) => ({ default: ACURetailPricing })
  )
)

type MonitorTab =
  | 'overview'
  | 'current'
  | 'probes'
  | 'history'
  | 'inventory'
  | 'models'
  | 'suppliers'
  | 'retail-pricing'
  | 'routing'

type ProbeInspectorState = {
  profile: ACUChannelMonitorProfile
  protocol: 'responses' | 'messages' | 'chat_completions' | 'gemini'
  result: ACUExecutionProfileProbeResult | null
  requestError?: string
}

type VeridropInspectorState = {
  profile: ACUChannelMonitorProfile
  protocol: string
  result: ACUVeridropResult | null
  method: 'veridrop' | 'gpttesticu'
  requestError?: string
}

type GlobalModelOption = {
  id: string
  hasConfiguredProfile: boolean
  autoRouteEnabled: boolean
}

type RoutingCandidate = NonNullable<
  ACUModelPoolEntry['routingCandidates']
>[number]

type CandidatePreferenceGroup = {
  modelId: string
  candidates: RoutingCandidate[]
}

type ProfileFilters = {
  model: string
  provider: string
  protocol: string
  state: string
}

const EMPTY_PROFILE_FILTERS: ProfileFilters = {
  model: '',
  provider: '',
  protocol: '',
  state: '',
}

export type ACUChannelMonitorFocus = {
  line: string
  model: string
  protocol: Exclude<ACUMonitorProtocol, 'all'>
}

function modelAutoRouteEnabled(model: ACUModelPoolEntry) {
  return model.autoRouteEnabled ?? model.routingEnabled ?? false
}

function buildCandidatePreferenceGroups(
  modelPool: ACUModelPoolEntry[],
  scores: Record<string, number>
): CandidatePreferenceGroup[] {
  const groups = new Map<string, CandidatePreferenceGroup>()
  for (const model of modelPool) {
    if (model.modelCategory !== 'text_agent' || !modelAutoRouteEnabled(model)) {
      continue
    }
    const candidates = model.routingCandidates?.length
      ? model.routingCandidates
      : [
          {
            candidateId: model.modelId,
            modelId: model.modelId,
            displayName: model.modelId,
            kind: 'base' as const,
            protocols: [] as Array<
              'responses' | 'messages' | 'chat_completions' | 'gemini'
            >,
            responsesProfileCount: 0,
            messagesProfileCount: 0,
          },
        ]
    groups.set(model.modelId, {
      modelId: model.modelId,
      candidates: [...candidates],
    })
  }

  const represented = new Set(
    [...groups.values()].flatMap((group) =>
      group.candidates.map((candidate) => candidate.candidateId)
    )
  )
  for (const candidateId of Object.keys(scores)) {
    if (represented.has(candidateId)) continue
    const modelId = candidateId.split('@')[0]
    const group = groups.get(modelId)
    const candidate: RoutingCandidate = {
      candidateId,
      modelId,
      displayName: candidateId,
      kind: 'base',
      protocols: [],
      responsesProfileCount: 0,
      messagesProfileCount: 0,
    }
    if (group) {
      group.candidates.push(candidate)
    } else {
      groups.set(modelId, { modelId, candidates: [candidate] })
    }
    represented.add(candidateId)
  }

  return [...groups.values()].sort((left, right) =>
    left.modelId.localeCompare(right.modelId)
  )
}

function buildAvailableModelEntries(
  modelPool: ACUModelPoolEntry[],
  profiles: ACUChannelMonitorProfile[]
): GlobalModelOption[] {
  const ids = new Set([
    ...modelPool.map((item) => item.modelId),
    ...profiles.map((item) => item.canonicalModel),
  ])
  return [...ids]
    .filter(Boolean)
    .sort()
    .map((id) => {
      const modelProfiles = profiles.filter(
        (item) => item.canonicalModel === id
      )
      return {
        id,
        hasConfiguredProfile: modelProfiles.some((item) => item.routingEnabled),
        autoRouteEnabled: modelProfiles.some((item) => item.routingEnabled),
      }
    })
}

function ms(value?: number) {
  if (!value) return 'n/a'
  return value < 1000
    ? `${Math.round(value)} ms`
    : `${(value / 1000).toFixed(1)} s`
}

function time(value?: string | null) {
  if (!value) return 'n/a'
  return new Date(value).toLocaleString()
}

function stateTone(state: string) {
  if (state === 'healthy') return 'secondary'
  if (state === 'degraded' || state === 'half_open') return 'outline'
  return 'destructive'
}

function profileFilterValues(
  profiles: ACUChannelMonitorProfile[],
  key: 'model' | 'provider' | 'protocol' | 'state'
) {
  if (key === 'model') return profiles.map((item) => item.canonicalModel)
  if (key === 'protocol') return profiles.flatMap((item) => item.protocol)
  return profiles.map((item) => item[key])
}

export function ACUChannelMonitor(
  props: {
    focus?: ACUChannelMonitorFocus
    tab?: MonitorTab
    onTabChange?: (tab: MonitorTab) => void
  } = {}
) {
  const { t } = useTranslation()
  const isAdmin = useIsAdmin()
  const isRoot = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  const queryClient = useQueryClient()
  const [localTab, setLocalTab] = useState<MonitorTab>('overview')
  const requestedTab = props.tab ?? localTab
  const rootTab = ['suppliers', 'retail-pricing', 'routing'].includes(
    requestedTab
  )
  const activeTab = !isAdmin || (rootTab && !isRoot) ? 'overview' : requestedTab
  const showMonitor = activeTab !== 'retail-pricing'
  const [quickOpen, setQuickOpen] = useState(false)
  const [showTrends, setShowTrends] = useState(false)
  const [probeCursor, setProbeCursor] = useState<string>()
  const [overviewLayout, setOverviewLayout] = useState<'channel' | 'model'>(
    isAdmin ? 'channel' : 'model'
  )
  const [range, setRange] = useState<ACUMonitorRange>('24h')
  const [probeRange, setProbeRange] = useState<ACUProbeTimelineRange>('48h')
  const [supplyStrategy, setSupplyStrategy] =
    useState<ACUSupplyStrategy>('balanced')
  const [protocol, setProtocol] = useState<ACUMonitorProtocol>('all')
  const [sort, setSort] = useState<ACUMonitorSort>('recommended')
  const [filters, setFilters] = useState<ProfileFilters>(EMPTY_PROFILE_FILTERS)
  const [appliedFilters, setAppliedFilters] = useState<ProfileFilters>(
    EMPTY_PROFILE_FILTERS
  )
  const [probeInspector, setProbeInspector] =
    useState<ProbeInspectorState | null>(null)
  const [veridropInspector, setVeridropInspector] =
    useState<VeridropInspectorState | null>(null)
  const [calibrationMessage, setCalibrationMessage] = useState('')
  const [selectedTokenId, setSelectedTokenId] = useState<number | null>(null)
  const [adminConfigScope, setAdminConfigScope] = useState<'global' | 'key'>(
    'key'
  )
  useEffect(() => {
    if (!props.focus) return
    // The focus prop intentionally resets the monitor view for deep links.
    // oxlint-disable-next-line react(set-state-in-effect)
    setProtocol(props.focus.protocol)
    // oxlint-disable-next-line react(set-state-in-effect)
    setLocalTab('overview')
    // oxlint-disable-next-line react(set-state-in-effect)
    setSort((current) => (current === 'routing_rank' ? 'recommended' : current))
    // oxlint-disable-next-line react(set-state-in-effect)
    setOverviewLayout('model')
  }, [props.focus])
  const query = useQuery({
    queryKey: [
      'acu-channel-monitor',
      range,
      supplyStrategy,
      'standard',
      '48h',
      protocol,
    ],
    queryFn: ({ signal }) =>
      getACUChannelMonitor(range, supplyStrategy, 'standard', '48h', protocol, {
        view: 'overview',
        signal,
      }),
    staleTime: MONITOR_REFRESH_MS,
    gcTime: MONITOR_REFRESH_MS,
    enabled: activeTab !== 'suppliers' && showMonitor,
    refetchInterval: MONITOR_REFRESH_MS,
  })
  const probeSummary = useQuery({
    queryKey: ['acu-monitor-probe-summary'],
    queryFn: ({ signal }) => getACUMonitorProbeSummary(signal),
    enabled: activeTab === 'overview',
    staleTime: 30_000,
    refetchInterval: ({ state }) => (state.data ? 60_000 : 15_000),
    retry: false,
  })
  const probeBars = useMemo(
    () =>
      probeSummary.data
        ? buildProbeBars(probeSummary.data, probeRange, protocol)
        : undefined,
    [probeSummary.data, probeRange, protocol]
  )
  let detailView: 'history' | 'timeline' | 'catalog' = 'catalog'
  if (activeTab === 'history') detailView = 'history'
  if (activeTab === 'probes') detailView = 'timeline'
  const detailQuery = useQuery({
    queryKey: [
      'acu-channel-monitor-detail',
      detailView,
      range,
      probeRange,
      protocol,
      probeCursor,
    ],
    queryFn: ({ signal }) =>
      getACUChannelMonitor(
        range,
        'balanced',
        'standard',
        probeRange,
        protocol,
        {
          view: detailView,
          cursor: detailView === 'timeline' ? probeCursor : undefined,
          signal,
        }
      ),
    enabled: ['history', 'probes', 'inventory', 'models', 'routing'].includes(
      activeTab
    ),
    staleTime: MONITOR_REFRESH_MS,
  })
  const details = detailQuery.data?.data
  const trend = useQuery({
    queryKey: ['acu-monitor-trends', range],
    queryFn: ({ signal }) =>
      getACUChannelMonitor(range, 'balanced', 'standard', '48h', 'all', {
        view: 'trend',
        signal,
      }),
    enabled: showTrends && activeTab === 'overview',
    refetchInterval: (query) =>
      query.state.data?.data?.summaryAt ? 60_000 : 5_000,
  })
  const trendRows =
    (showTrends ? trend.data?.data?.history : undefined) ??
    query.data?.data?.history
  const apiKeysQuery = useQuery({
    queryKey: ['channel-monitor-api-keys'],
    queryFn: () => getApiKeys({ p: 1, size: 100 }),
    enabled: showMonitor,
    staleTime: 60_000,
  })
  const apiKeys = useMemo(
    () => apiKeysQuery.data?.data?.items ?? [],
    [apiKeysQuery.data?.data?.items]
  )
  useEffect(() => {
    if (
      selectedTokenId != null &&
      apiKeys.some((token) => token.id === selectedTokenId)
    ) {
      return
    }
    const defaultToken =
      apiKeys.find((token) => token.status === 1) ?? apiKeys[0]
    // The selected key must follow the first available active key.
    // oxlint-disable-next-line react(set-state-in-effect)
    setSelectedTokenId(defaultToken?.id ?? null)
  }, [apiKeys, selectedTokenId])
  const selectedToken = useMemo<ApiKey | undefined>(
    () => apiKeys.find((token) => token.id === selectedTokenId),
    [apiKeys, selectedTokenId]
  )
  const tokenProfileRoutingQuery = useQuery({
    queryKey: ['acu-token-profile-routing', selectedTokenId],
    queryFn: () => getACUTokenProfileRouting(selectedTokenId as number),
    enabled: selectedTokenId != null && showMonitor,
    staleTime: 15_000,
  })
  const tokenProfileRoutingMutation = useMutation({
    mutationKey: ['acu-token-profile-save'],
    scope: { id: `acu-token-profile-save:${selectedTokenId}` },
    mutationFn: (input: {
      tokenId: number
      executionProfileId?: string
      enabled?: boolean
      weight?: number
      inheritWeight?: boolean
      modelId?: string
      profileStates?: Record<string, boolean>
    }) =>
      updateACUTokenProfileRouting(input.tokenId, input.executionProfileId, {
        enabled: input.enabled,
        weight: input.weight,
        inheritWeight: input.inheritWeight,
        modelId: input.modelId,
        profileStates: input.profileStates,
      }),
    onSuccess: async (response) => {
      await queryClient.cancelQueries({
        queryKey: ['acu-token-profile-routing', response.data?.tokenId],
      })
      queryClient.setQueryData(
        ['acu-token-profile-routing', response.data?.tokenId],
        response
      )
      void queryClient.invalidateQueries({
        queryKey: ['channel-monitor-api-keys'],
      })
    },
  })
  const pendingTokenEdits = useMutationState({
    filters: { mutationKey: ['acu-token-profile-save'], status: 'pending' },
    select: (mutation) =>
      mutation.state.variables as {
        tokenId: number
        executionProfileId?: string
        profileStates?: Record<string, boolean>
      },
  })
  const pendingNoteEdits = useMutationState({
    filters: { mutationKey: ['acu-profile-note-save'], status: 'pending' },
    select: (mutation) =>
      (mutation.state.variables as { executionProfileId: string })
        .executionProfileId,
  })
  const updateMonitorProfiles = (
    update: (profile: ACUChannelMonitorProfile) => ACUChannelMonitorProfile
  ) => {
    queryClient.setQueriesData<
      Awaited<ReturnType<typeof getACUChannelMonitor>>
    >({ queryKey: ['acu-channel-monitor'] }, (current) =>
      current?.data
        ? {
            ...current,
            data: {
              ...current.data,
              profiles: current.data.profiles.map(update),
            },
          }
        : current
    )
  }
  const profileNoteMutation = useMutation({
    mutationKey: ['acu-profile-note-save'],
    mutationFn: (input: { executionProfileId: string; note: string }) =>
      updateACUProfilePublicNote(input.executionProfileId, input.note),
    onSuccess: async (response) => {
      await queryClient.cancelQueries({ queryKey: ['acu-channel-monitor'] })
      updateMonitorProfiles((profile) =>
        profile.executionProfileId === response.data?.executionProfileId
          ? { ...profile, publicNote: response.data.note }
          : profile
      )
      void queryClient.invalidateQueries({
        queryKey: ['acu-channel-monitor'],
        refetchType: 'none',
      })
    },
  })
  const pause = useMutation({
    mutationFn: ({
      channel,
      duration,
    }: {
      channel: string
      duration: 30 | 120
    }) => pauseACUChannel(channel, duration),
    onSuccess: () => {
      toast.success(t('Channel paused'))
      void queryClient.invalidateQueries({ queryKey: ['acu-channel-monitor'] })
    },
    onError: () => toast.error(t('Channel pause failed')),
  })
  const globalRoutingPolicyQuery = useQuery({
    queryKey: ['acu-global-routing-policy'],
    queryFn: getACUGlobalRoutingPolicy,
    enabled: isAdmin && showMonitor,
  })
  const globalRoutingMutation = useMutation({
    mutationKey: ['acu-global-profile-save'],
    mutationFn: (input: {
      profileId: string
      enabled?: boolean
      weight?: number
    }) =>
      updateACUGlobalProfileRouting(input.profileId, {
        enabled: input.enabled,
        weight: input.weight,
      }),
    onSuccess: async (_, input) => {
      await queryClient.cancelQueries({ queryKey: ['acu-channel-monitor'] })
      updateMonitorProfiles((profile) =>
        profile.executionProfileId === input.profileId
          ? {
              ...profile,
              ...(input.enabled === undefined
                ? {}
                : { routingEnabled: input.enabled }),
              ...(input.weight === undefined
                ? {}
                : { routingWeight: input.weight }),
            }
          : profile
      )
      void queryClient.invalidateQueries({
        queryKey: ['acu-global-routing-policy'],
      })
      void queryClient.invalidateQueries({
        queryKey: ['acu-token-profile-routing'],
      })
      void queryClient.invalidateQueries({ queryKey: ['acu-channel-monitor'] })
      toast.success(t('Global routing updated'))
    },
    onError: (error) =>
      toast.error(
        error instanceof Error
          ? error.message
          : t('Global routing update failed')
      ),
  })
  const probeMutation = useMutation({
    mutationFn: ({
      executionProfileId,
      protocol,
    }: {
      executionProfileId: string
      protocol: 'responses' | 'messages' | 'chat_completions' | 'gemini'
    }) => probeACUExecutionProfileById(executionProfileId, protocol),
    onSuccess: async (result) => {
      await queryClient.invalidateQueries({
        queryKey: ['acu-channel-monitor'],
      })
      setProbeInspector((current) =>
        current
          ? {
              ...current,
              result: result.data ?? null,
              requestError: result.data
                ? undefined
                : result.message || t('Targeted Probe failed'),
            }
          : current
      )
    },
    onError: (error) =>
      setProbeInspector((current) =>
        current
          ? {
              ...current,
              requestError:
                error instanceof Error ? error.message : t('Probe failed'),
            }
          : current
      ),
  })
  const veridropMutation = useMutation({
    mutationFn: ({
      executionProfileId,
      protocol,
    }: {
      executionProfileId: string
      protocol: 'responses' | 'messages' | 'chat_completions' | 'gemini'
    }) => runACUProfileVeridrop(executionProfileId, protocol),
    onSuccess: (result) => {
      setVeridropInspector((current) =>
        current
          ? {
              ...current,
              result: result.data ?? null,
              requestError: result.data
                ? undefined
                : result.message || t('Veridrop check failed'),
            }
          : current
      )
    },
    onError: (error) =>
      setVeridropInspector((current) =>
        current
          ? {
              ...current,
              requestError:
                error instanceof Error
                  ? error.message
                  : t('Veridrop check failed'),
            }
          : current
      ),
  })
  const gpttesticuMutation = useMutation({
    mutationFn: (input: { executionProfileId: string; tokenId: number }) =>
      runACUProfileGpttesticu(input.executionProfileId, input.tokenId),
    onSuccess: (result) => {
      setVeridropInspector((current) =>
        current && current.method === 'gpttesticu'
          ? {
              ...current,
              result: result.data ?? null,
              requestError: result.data
                ? undefined
                : result.message || t('gpttesticu check failed'),
            }
          : current
      )
      void queryClient.invalidateQueries({
        queryKey: [
          'gpttesticu-history',
          gpttesticuMutation.variables?.executionProfileId,
        ],
      })
    },
    onError: (error) =>
      setVeridropInspector((current) =>
        current && current.method === 'gpttesticu'
          ? {
              ...current,
              requestError:
                error instanceof Error
                  ? error.message
                  : t('gpttesticu check failed'),
            }
          : current
      ),
  })
  const calibrationMutation = useMutation({
    mutationFn: (input: {
      executionProfileId: string
      observedBillingMultiplier: number
      creditsPerCny?: number
      routingWeight: number
    }) =>
      reconcileACUExecutionProfileCalibration(input.executionProfileId, {
        observedBillingMultiplier: input.observedBillingMultiplier,
        creditsPerCny: input.creditsPerCny,
        routingWeight: input.routingWeight,
      }),
    onSuccess: () => {
      setCalibrationMessage(t('Saved'))
      void Promise.all([
        queryClient.invalidateQueries({ queryKey: ['acu-channel-monitor'] }),
        queryClient.invalidateQueries({ queryKey: ['acu-execution-profiles'] }),
        queryClient.invalidateQueries({
          queryKey: ['acu-token-profile-routing'],
        }),
      ])
    },
    onError: (error) =>
      setCalibrationMessage(
        error instanceof Error ? error.message : t('Calibration failed')
      ),
  })
  const allProfiles = useMemo(
    () => query.data?.data?.profiles ?? [],
    [query.data?.data?.profiles]
  )
  const protocolProfiles = useMemo(
    () => filterProfilesByProtocol(allProfiles, protocol),
    [allProfiles, protocol]
  )
  const profiles = useMemo(() => {
    if (activeTab !== 'current') return []
    return sortMonitorProfiles(
      protocolProfiles.filter(
        (profile) =>
          (!appliedFilters.model ||
            profile.canonicalModel === appliedFilters.model) &&
          (!appliedFilters.provider ||
            profile.provider === appliedFilters.provider) &&
          (!appliedFilters.protocol ||
            profile.protocol.includes(appliedFilters.protocol)) &&
          (!appliedFilters.state || profile.state === appliedFilters.state)
      ),
      sort
    )
  }, [activeTab, appliedFilters, protocolProfiles, sort])
  const channelGroups = useMemo(() => {
    if (activeTab !== 'overview' || overviewLayout !== 'channel') return []
    return sortMonitorChannels(
      groupACUChannels(
        protocolProfiles,
        trendRows ?? [],
        range,
        query.data?.data?.generatedAt,
        query.data?.data?.probeHistory ?? []
      ),
      sort
    )
  }, [
    activeTab,
    overviewLayout,
    protocolProfiles,
    query.data?.data?.generatedAt,
    trendRows,
    query.data?.data?.probeHistory,
    range,
    sort,
  ])
  const legacyModelProbeRange =
    !probeSummary.data && query.data?.data?.probeHistory?.length
      ? probeRange
      : null
  const modelGroups = useMemo(() => {
    if (activeTab !== 'overview' || (isAdmin && overviewLayout !== 'model')) {
      return []
    }
    const groups = sortMonitorModels(
      groupACUModels(
        protocolProfiles,
        trendRows ?? [],
        range,
        query.data?.data?.generatedAt,
        query.data?.data?.probeHistory ?? [],
        legacyModelProbeRange
      ),
      sort
    )
    if (!props.focus) return groups
    return groups.filter((group) => group.modelId === props.focus?.model)
  }, [
    activeTab,
    isAdmin,
    overviewLayout,
    protocolProfiles,
    query.data?.data?.generatedAt,
    trendRows,
    query.data?.data?.probeHistory,
    legacyModelProbeRange,
    props.focus,
    range,
    sort,
  ])
  const globalProfileActions =
    isAdmin && adminConfigScope === 'global'
      ? {
          policy: globalRoutingPolicyQuery.data,
          isTogglePending: (profileId: string) =>
            globalRoutingMutation.isPending &&
            globalRoutingMutation.variables?.profileId === profileId,
          onToggleRouting: (
            profile: ACUChannelMonitorProfile,
            enabled: boolean
          ) => {
            globalRoutingMutation.mutate({
              profileId: profile.executionProfileId,
              enabled,
            })
          },
          onSetWeight: (profile: ACUChannelMonitorProfile, weight: number) => {
            return globalRoutingMutation.mutateAsync({
              profileId: profile.executionProfileId,
              weight,
            })
          },
        }
      : undefined
  const profileActions = isRoot
    ? {
        isProbePending: (profileId: string) =>
          probeMutation.isPending &&
          probeMutation.variables?.executionProfileId === profileId,
        onProbe: (profile: ACUChannelMonitorProfile, probeProtocol: string) => {
          setCalibrationMessage('')
          setProbeInspector({
            profile,
            protocol: probeProtocol as ProbeInspectorState['protocol'],
            result: null,
          })
          probeMutation.mutate({
            executionProfileId: profile.executionProfileId,
            protocol: probeProtocol as
              | 'responses'
              | 'messages'
              | 'chat_completions'
              | 'gemini',
          })
        },
      }
    : undefined
  const veridropActions = {
    isPending: (profileId: string) =>
      veridropMutation.isPending &&
      veridropMutation.variables?.executionProfileId === profileId,
    onCheck: (profile: ACUChannelMonitorProfile, checkProtocol: string) => {
      setVeridropInspector({
        profile,
        protocol: checkProtocol,
        method: 'veridrop',
        result: null,
      })
      veridropMutation.mutate({
        executionProfileId: profile.executionProfileId,
        protocol: checkProtocol as
          | 'responses'
          | 'messages'
          | 'chat_completions'
          | 'gemini',
      })
    },
  }
  const gpttesticuActions =
    selectedTokenId != null
      ? {
          isPending: (profileId: string) =>
            gpttesticuMutation.isPending &&
            gpttesticuMutation.variables?.executionProfileId === profileId,
          onCheck: (profile: ACUChannelMonitorProfile) => {
            setVeridropInspector({
              profile,
              protocol: 'responses',
              method: 'gpttesticu',
              result: null,
            })
          },
          onStart: (profile: ACUChannelMonitorProfile) => {
            gpttesticuMutation.mutate({
              executionProfileId: profile.executionProfileId,
              tokenId: selectedTokenId,
            })
          },
        }
      : undefined
  const tokenProfileActions =
    selectedToken &&
    selectedTokenId != null &&
    (!isAdmin || adminConfigScope === 'key')
      ? {
          tokenName: selectedToken.name,
          maskedKey: selectedToken.key,
          scope: tokenProfileRoutingQuery.data?.data,
          isPending: (profileId: string) =>
            pendingTokenEdits.some(
              (edit) =>
                edit.tokenId === selectedTokenId &&
                (edit.executionProfileId === profileId ||
                  edit.profileStates?.[profileId] !== undefined)
            ),
          onToggle: (profile: ACUChannelMonitorProfile, enabled: boolean) => {
            return tokenProfileRoutingMutation.mutateAsync({
              tokenId: selectedTokenId,
              executionProfileId: profile.executionProfileId,
              enabled,
            })
          },
          onSetWeight: (profile: ACUChannelMonitorProfile, weight: number) => {
            return tokenProfileRoutingMutation.mutateAsync({
              tokenId: selectedTokenId,
              executionProfileId: profile.executionProfileId,
              weight,
            })
          },
          onInheritWeight: (profile: ACUChannelMonitorProfile) => {
            return tokenProfileRoutingMutation.mutateAsync({
              tokenId: selectedTokenId,
              executionProfileId: profile.executionProfileId,
              inheritWeight: true,
            })
          },
          onApply: (modelId: string, profileStates: Record<string, boolean>) =>
            tokenProfileRoutingMutation.mutateAsync({
              tokenId: selectedTokenId,
              modelId,
              profileStates,
            }),
        }
      : undefined
  const globalPriceRangeScope = useMemo(() => {
    const profiles = query.data?.data?.profiles ?? []
    return {
      globalProfileIds: profiles.map((profile) => profile.executionProfileId),
      effectiveProfileIds: profiles
        .filter((profile) => profile.routingEnabled)
        .map((profile) => profile.executionProfileId),
    }
  }, [query.data?.data?.profiles])
  const priceRangeActions =
    isAdmin && adminConfigScope === 'global'
      ? {
          scope: globalPriceRangeScope,
          pending: globalRoutingMutation.isPending,
          onApply: async (
            _modelId: string,
            states: Record<string, boolean>
          ) => {
            await Promise.all(
              Object.entries(states).map(([profileId, enabled]) =>
                updateACUGlobalProfileRouting(profileId, { enabled })
              )
            )
            await Promise.all([
              queryClient.invalidateQueries({
                queryKey: ['acu-global-routing-policy'],
              }),
              queryClient.invalidateQueries({
                queryKey: ['acu-channel-monitor'],
              }),
              queryClient.invalidateQueries({
                queryKey: ['acu-token-profile-routing'],
              }),
            ])
          },
          targetLabel: t('Global routing'),
        }
      : undefined
  const profileNoteActions = isAdmin
    ? {
        isPending: (profileId: string) => pendingNoteEdits.includes(profileId),
        onEdit: (profile: ACUChannelMonitorProfile, note: string) => {
          return profileNoteMutation.mutateAsync({
            executionProfileId: profile.executionProfileId,
            note,
          })
        },
      }
    : undefined
  const summary = summarizeMonitorProfiles(protocolProfiles)
  const sortLabel = {
    recommended: t('Availability first (recommended)'),
    routing_rank: t('Model-local routing rank'),
    usage: t('Usage high to low'),
    cost: t('Estimated cost low to high'),
    reliability: t('Reliability high to low'),
    speed: t('Response speed fast to slow'),
    recent_issue: t('Most recent issue'),
  }[sort]
  const filtersDirty =
    filters.model !== appliedFilters.model ||
    filters.provider !== appliedFilters.provider ||
    filters.protocol !== appliedFilters.protocol ||
    filters.state !== appliedFilters.state
  const statItems = [
    [t('Configured'), summary.configured, Activity],
    [t('Currently available'), summary.eligible, HeartPulse],
    [t('Cooling down or recovering'), summary.recovering, Clock3],
    [t('Independent available channels'), summary.channels, Network],
    [t('Available models'), summary.models, ShieldCheck],
    [
      t('Production requests in range'),
      query.data?.data?.view === 'overview' && !query.data.data.summaryAt
        ? '—'
        : summary.requests,
      Table2,
    ],
  ] as const
  return (
    <div className='flex h-full min-h-0 flex-col gap-4 overflow-x-hidden overflow-y-auto pb-4'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <div>
          <h2 className='text-base font-semibold'>
            {t('Model Supply Monitor')}
          </h2>
          <p className='text-muted-foreground text-xs'>
            {t(
              'View model supply availability, automatic recovery status, and verified inventory.'
            )}
          </p>
        </div>
        {activeTab !== 'suppliers' && showMonitor && (
          <Button
            variant='outline'
            size='icon'
            title={t('Refresh')}
            onClick={() => void query.refetch()}
          >
            <RefreshCw className='size-4' />
          </Button>
        )}
      </div>
      {isRoot && showMonitor && (
        <details
          className='border-y px-3 py-2 text-xs'
          onToggle={(event) => setQuickOpen(event.currentTarget.open)}
        >
          <summary className='w-fit cursor-pointer font-medium'>
            {t('Quick Profile configuration')}
          </summary>
          {quickOpen && <ACUMonitorQuickCalibration />}
        </details>
      )}
      <div
        hidden={!showMonitor}
        className='bg-card/50 rounded-lg border p-3 sm:p-4'
      >
        <div className='grid gap-3 lg:grid-cols-[minmax(18rem,1.35fr)_minmax(16rem,1fr)]'>
          <div className='space-y-2'>
            {isAdmin && (
              <div
                className='bg-muted inline-flex h-8 rounded-md p-0.5'
                aria-label={t('Configuration target')}
              >
                {(['global', 'key'] as const).map((scope) => (
                  <Button
                    key={scope}
                    size='sm'
                    variant={adminConfigScope === scope ? 'default' : 'ghost'}
                    className='h-7 px-3 text-xs'
                    aria-pressed={adminConfigScope === scope}
                    onClick={() => setAdminConfigScope(scope)}
                  >
                    {scope === 'global'
                      ? t('Global configuration')
                      : t('API key configuration')}
                  </Button>
                ))}
              </div>
            )}
            {(!isAdmin || adminConfigScope === 'key') && (
              <label className='block min-w-0 space-y-1 text-xs'>
                <span className='text-muted-foreground'>{t('API key')}</span>
                <select
                  aria-label={t('API key')}
                  className='bg-background h-9 w-full min-w-0 rounded-md border px-2.5 text-sm'
                  value={selectedTokenId ?? ''}
                  disabled={apiKeysQuery.isLoading || apiKeys.length === 0}
                  onChange={(event) =>
                    setSelectedTokenId(
                      event.target.value ? Number(event.target.value) : null
                    )
                  }
                >
                  {apiKeys.length === 0 ? (
                    <option value=''>{t('No API keys')}</option>
                  ) : null}
                  {apiKeys.map((token) => (
                    <option key={token.id} value={token.id}>
                      {token.name} · {token.key}
                    </option>
                  ))}
                </select>
              </label>
            )}
          </div>
          {selectedToken && (!isAdmin || adminConfigScope === 'key') && (
            <div className='bg-muted/35 flex min-w-0 flex-wrap content-center gap-x-5 gap-y-2 rounded-md px-3 py-2 text-xs'>
              <div className='min-w-0'>
                <div className='text-muted-foreground'>
                  {t('Profile scope')}
                </div>
                <div className='mt-0.5 truncate font-medium'>
                  {tokenProfileRoutingQuery.data?.data?.custom
                    ? t('Custom')
                    : t('Following global routing')}
                </div>
              </div>
              <div className='min-w-0'>
                <div className='text-muted-foreground'>{t('Scope')}</div>
                <div className='mt-0.5 font-medium tabular-nums'>
                  {t(
                    '{{enabled}} of {{total}} globally allowed Profiles enabled',
                    {
                      enabled:
                        tokenProfileRoutingQuery.data?.data?.effectiveProfileIds
                          .length ?? 0,
                      total:
                        tokenProfileRoutingQuery.data?.data?.globalProfileIds
                          .length ?? 0,
                    }
                  )}
                </div>
              </div>
            </div>
          )}
          {isAdmin && adminConfigScope === 'global' && (
            <div className='bg-muted/35 flex min-w-0 flex-wrap content-center gap-x-5 gap-y-2 rounded-md px-3 py-2 text-xs'>
              <div>
                <div className='text-muted-foreground'>
                  {t('Configuration target')}
                </div>
                <div className='mt-0.5 font-medium'>
                  {t('Global configuration')}
                </div>
              </div>
              <div>
                <div className='text-muted-foreground'>{t('Scope')}</div>
                <div className='mt-0.5 font-medium tabular-nums'>
                  {t('{{enabled}} of {{total}} Profiles enabled', {
                    enabled: globalPriceRangeScope.effectiveProfileIds.length,
                    total: globalPriceRangeScope.globalProfileIds.length,
                  })}
                </div>
              </div>
            </div>
          )}
        </div>
        <div className='mt-3 grid gap-2 border-t pt-3 sm:grid-cols-2 xl:grid-cols-[repeat(4,minmax(0,1fr))_minmax(14rem,1.35fr)]'>
          {isAdmin && (
            <>
              <label className='min-w-0 space-y-1 text-xs'>
                <span className='text-muted-foreground'>{t('Time range')}</span>
                <select
                  aria-label={t('Time range')}
                  className='bg-background h-8 w-full rounded-md border px-2 text-xs'
                  value={range}
                  onChange={(event) =>
                    setRange(event.target.value as ACUMonitorRange)
                  }
                >
                  <option value='1h'>1h</option>
                  <option value='6h'>6h</option>
                  <option value='24h'>24h</option>
                  <option value='7d'>7d</option>
                </select>
              </label>
              <label className='min-w-0 space-y-1 text-xs'>
                <span className='text-muted-foreground'>
                  {t('Scoring strategy')}
                </span>
                <select
                  aria-label={t('Scoring strategy')}
                  className='bg-background h-8 w-full rounded-md border px-2 text-xs'
                  value={supplyStrategy}
                  onChange={(event) =>
                    setSupplyStrategy(event.target.value as ACUSupplyStrategy)
                  }
                >
                  <option value='balanced'>{t('Balanced')}</option>
                  <option value='lowest_cost'>{t('Lowest cost')}</option>
                  <option value='low_latency'>{t('Low latency')}</option>
                  <option value='high_reliability'>
                    {t('High reliability')}
                  </option>
                </select>
              </label>
              <label className='min-w-0 space-y-1 text-xs'>
                <span className='text-muted-foreground'>{t('Sort')}</span>
                <select
                  aria-label={t('Sort')}
                  className='bg-background h-8 w-full rounded-md border px-2 text-xs'
                  value={sort}
                  onChange={(event) =>
                    setSort(event.target.value as ACUMonitorSort)
                  }
                >
                  <option value='recommended'>
                    {t('Availability first (recommended)')}
                  </option>
                  {isAdmin && activeTab === 'current' && (
                    <option value='routing_rank'>
                      {t('Model-local routing rank')}
                    </option>
                  )}
                  <option value='usage'>{t('Usage high to low')}</option>
                  {isAdmin && (
                    <option value='cost'>
                      {t('Estimated cost low to high')}
                    </option>
                  )}
                  <option value='reliability'>
                    {t('Reliability high to low')}
                  </option>
                  <option value='speed'>
                    {t('Response speed fast to slow')}
                  </option>
                  <option value='recent_issue'>{t('Most recent issue')}</option>
                </select>
              </label>
            </>
          )}
          <div className='min-w-0 space-y-1 text-xs sm:col-span-2 xl:col-span-1'>
            <span className='text-muted-foreground'>{t('Protocol')}</span>
            <div
              className='bg-muted flex min-h-8 max-w-full flex-nowrap overflow-x-auto rounded-md p-0.5'
              aria-label={t('Protocol')}
            >
              {(
                [
                  ['all', t('All')],
                  ...(
                    [
                      'responses',
                      'messages',
                      'chat_completions',
                      'gemini',
                      'systemone',
                    ] as const
                  ).map((value) => [value, protocolLabel(value, t)] as const),
                ] as const
              ).map(([value, label]) => (
                <Button
                  key={value}
                  type='button'
                  size='sm'
                  variant={protocol === value ? 'default' : 'ghost'}
                  className='h-7 shrink-0 px-2 text-xs whitespace-nowrap'
                  aria-pressed={protocol === value}
                  onClick={() => {
                    setProtocol(value)
                    setProbeCursor(undefined)
                  }}
                >
                  <span>
                    {value === 'all' ? label : protocolCompactLabel(value)}
                  </span>
                </Button>
              ))}
            </div>
          </div>
        </div>
      </div>
      <div className='bg-muted/30 text-muted-foreground border-primary/40 flex items-start gap-2 rounded-md border-l-2 px-3 py-2 text-xs'>
        <ShieldCheck className='mt-0.5 size-3.5 shrink-0' aria-hidden='true' />
        <div>
          {t(
            'Route eligible means this Profile can currently take production requests. A fresh Probe only means a recent check ran; it does not mean the check passed.'
          )}
          {protocol === 'messages' &&
          summary.channels === 1 &&
          summary.eligible > 0 ? (
            <div className='text-foreground mt-1 font-medium'>
              {t(
                'Currently available Anthropic Messages supply is concentrated in one independent channel.'
              )}
            </div>
          ) : null}
        </div>
      </div>
      {showMonitor && query.isError && (
        <div className='text-destructive border-destructive/30 bg-destructive/5 flex items-start gap-2 rounded border p-3 text-xs'>
          <AlertCircle className='mt-0.5 size-4 shrink-0' />
          <div>
            <div className='font-medium'>
              {t('Channel monitor data could not be loaded')}
            </div>
            <div className='mt-1'>
              {query.error instanceof Error
                ? query.error.message
                : t('Please refresh and try again')}
            </div>
          </div>
        </div>
      )}
      {showMonitor && query.isLoading && !query.data && (
        <div className='text-muted-foreground rounded border p-6 text-center text-xs'>
          {t('Loading channel inventory...')}
        </div>
      )}
      {showMonitor && (
        <div className='bg-border grid grid-cols-2 gap-px overflow-hidden rounded-md border md:grid-cols-3 xl:grid-cols-6'>
          {statItems.map(([label, value, Icon]) => (
            <div key={label} className='bg-background min-w-0 p-2.5 sm:p-3'>
              <div className='text-muted-foreground flex items-start gap-1.5 text-[11px] leading-4'>
                <Icon className='size-3.5' />
                {label}
              </div>
              <div className='mt-1 text-base font-semibold tabular-nums'>
                {value}
              </div>
            </div>
          ))}
        </div>
      )}
      <Tabs
        value={activeTab}
        onValueChange={(value) => {
          if (!value) return
          if (props.onTabChange) props.onTabChange(value as MonitorTab)
          else setLocalTab(value as MonitorTab)
          if (value !== 'current') {
            setSort((current) =>
              current === 'routing_rank' ? 'recommended' : current
            )
          }
        }}
        className='min-w-0'
      >
        <div className='max-w-full overflow-x-auto pb-1'>
          <TabsList className='min-w-max'>
            <TabsTrigger value='overview'>{t('Overview')}</TabsTrigger>
            {isAdmin && (
              <>
                <TabsTrigger value='current'>{t('Profiles')}</TabsTrigger>
                <TabsTrigger value='probes'>{t('Probe history')}</TabsTrigger>
                <TabsTrigger value='history'>{t('History')}</TabsTrigger>
                <TabsTrigger value='inventory'>
                  {t('Supply inventory')}
                </TabsTrigger>
                <TabsTrigger value='models'>{t('Model pool')}</TabsTrigger>
                {isRoot && (
                  <TabsTrigger value='suppliers'>
                    {t('Supplier balances')}
                  </TabsTrigger>
                )}
                {isRoot && (
                  <TabsTrigger value='retail-pricing'>
                    {t('ACU Model Multipliers')}
                  </TabsTrigger>
                )}
                {isRoot && (
                  <TabsTrigger value='routing'>
                    {t('Router configuration')}
                  </TabsTrigger>
                )}
              </>
            )}
          </TabsList>
        </div>
        <TabsContent value='overview' className='min-w-0 space-y-3'>
          <Button
            size='sm'
            variant='outline'
            aria-pressed={showTrends}
            onClick={() => setShowTrends((value) => !value)}
          >
            <Activity className='size-4' />
            {t('Production trends')}
          </Button>
          {showTrends && (
            <span role='status' className='text-muted-foreground text-xs'>
              {trend.data?.data?.summaryAt
                ? `${t('Last updated')}: ${new Date(trend.data.data.summaryAt).toLocaleString()}`
                : t('No samples')}
            </span>
          )}
          {query.data?.data?.view === 'overview' &&
            query.data.data.summaryAt && (
              <div className='text-muted-foreground text-xs' role='status'>
                {t('Last updated')}:{' '}
                {new Date(query.data.data.summaryAt).toLocaleString()}
                {Date.now() - Date.parse(query.data.data.summaryAt) > 300_000 &&
                  ` · ${t('Stale')}`}
              </div>
            )}
          {isAdmin && query.data?.data?.view === 'overview' && (
            <div className='text-muted-foreground text-xs' role='status'>
              {query.data.data.rankSummaryAt
                ? t('Ranking snapshot: {{time}}', {
                    time: new Date(
                      query.data.data.rankSummaryAt
                    ).toLocaleTimeString(),
                  })
                : t('Ranking snapshot pending')}
              {query.data.data.rankSummaryAt &&
                Date.now() - Date.parse(query.data.data.rankSummaryAt) >
                  6 * 60_000 &&
                ` · ${t('Stale')}`}
            </div>
          )}
          {(isAdmin || overviewLayout === 'model') && (
            <div className='flex flex-wrap items-center justify-between gap-3 border-b pb-2'>
              <div className='flex min-w-0 flex-wrap items-center gap-2'>
                {isAdmin && (
                  <>
                    <span className='text-muted-foreground text-xs font-medium'>
                      {t('Layout')}
                    </span>
                    <div
                      className='bg-muted inline-flex rounded-md p-0.5'
                      aria-label={t('Layout')}
                    >
                      <Button
                        size='sm'
                        variant={
                          overviewLayout === 'channel' ? 'default' : 'ghost'
                        }
                        className='h-7 px-2.5 text-xs'
                        aria-pressed={overviewLayout === 'channel'}
                        onClick={() => setOverviewLayout('channel')}
                      >
                        <Network className='size-3.5' />
                        {t('By channel')}
                      </Button>
                      <Button
                        size='sm'
                        variant={
                          overviewLayout === 'model' ? 'default' : 'ghost'
                        }
                        className='h-7 px-2.5 text-xs'
                        aria-pressed={overviewLayout === 'model'}
                        onClick={() => setOverviewLayout('model')}
                      >
                        <Table2 className='size-3.5' />
                        {t('By model')}
                      </Button>
                    </div>
                  </>
                )}
                <span className='text-muted-foreground ml-1 text-xs font-medium'>
                  {protocol === 'all'
                    ? t('Probe history · all protocols')
                    : `${t('Probe history')} · ${protocolLabel(protocol, t)}`}
                </span>
                <div className='bg-muted inline-flex rounded-md p-0.5'>
                  {(['24h', '48h', '7d'] as const).map((value) => (
                    <Button
                      key={value}
                      size='sm'
                      variant={probeRange === value ? 'default' : 'ghost'}
                      className='h-7 px-2.5 text-xs'
                      aria-pressed={probeRange === value}
                      onClick={() => {
                        setProbeRange(value)
                        setProbeCursor(undefined)
                      }}
                    >
                      {value}
                    </Button>
                  ))}
                </div>
                <span className='text-muted-foreground text-xs' role='status'>
                  {!probeSummary.data &&
                    (probeSummary.isError
                      ? t('Probe snapshot unavailable')
                      : t('Probe snapshot pending'))}
                  {probeSummary.data &&
                    t('Probe snapshot: {{time}}', {
                      time: new Date(
                        probeSummary.data.observedAt
                      ).toLocaleTimeString(),
                    })}
                  {probeSummary.data &&
                    (probeSummary.isError ||
                      Date.now() - probeSummary.data.observedAt > 6 * 60_000) &&
                    ` · ${t('Stale')}`}
                </span>
              </div>
              {isAdmin ? (
                <div className='text-muted-foreground flex items-center gap-2 text-xs'>
                  <span>{t('Sort')}</span>
                  <Badge variant='outline' className='font-normal'>
                    {sortLabel}
                  </Badge>
                </div>
              ) : null}
            </div>
          )}
          <div className='grid min-w-0 gap-3 xl:grid-cols-2'>
            {overviewLayout === 'channel'
              ? channelGroups.map((channel) => (
                  <ACUChannelHealthCard
                    key={channel.channel}
                    channel={channel}
                    showDiagnostics={isAdmin}
                    generatedAt={query.data?.data?.generatedAt ?? ''}
                    probeBars={probeBars}
                    probeRange={probeRange}
                    monitorProtocol={protocol}
                    profileActions={profileActions}
                    globalProfileActions={globalProfileActions}
                    veridropActions={veridropActions}
                    gpttesticuActions={gpttesticuActions}
                    profileNoteActions={profileNoteActions}
                    tokenProfileActions={tokenProfileActions}
                  />
                ))
              : modelGroups.map((model) => (
                  <ACUModelHealthCard
                    key={model.modelId}
                    model={model}
                    probeBars={probeBars}
                    focusedLine={props.focus?.line}
                    showDiagnostics={isAdmin}
                    probeRange={probeRange}
                    monitorProtocol={protocol}
                    profileActions={profileActions}
                    globalProfileActions={globalProfileActions}
                    veridropActions={veridropActions}
                    gpttesticuActions={gpttesticuActions}
                    tokenProfileActions={tokenProfileActions}
                    priceRangeActions={
                      priceRangeActions
                        ? {
                            ...priceRangeActions,
                            currentRangeLabel: t('Current global factor range'),
                          }
                        : undefined
                    }
                    profileNoteActions={profileNoteActions}
                  />
                ))}
          </div>
          {((overviewLayout === 'channel' && channelGroups.length === 0) ||
            (overviewLayout === 'model' && modelGroups.length === 0)) &&
            !query.isLoading && (
              <div className='text-muted-foreground rounded border p-8 text-center text-xs'>
                {t('No model profiles')}
              </div>
            )}
        </TabsContent>
        <TabsContent value='current' className='min-w-0 space-y-3'>
          <div className='bg-card/50 rounded-lg border p-2.5 sm:p-3'>
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <div className='flex items-center gap-2'>
                <span className='text-sm font-semibold'>{t('Profiles')}</span>
                <Badge variant='outline' className='font-normal tabular-nums'>
                  {profiles.length} / {protocolProfiles.length}
                </Badge>
                {filtersDirty ? (
                  <Badge variant='warning'>{t('Pending')}</Badge>
                ) : null}
              </div>
              <div className='text-muted-foreground text-xs'>
                {t('Sort')}:{' '}
                <span className='text-foreground'>{sortLabel}</span>
              </div>
            </div>
            <div className='mt-3 grid min-w-0 gap-2 sm:grid-cols-2 xl:grid-cols-[repeat(4,minmax(0,1fr))_auto]'>
              {(
                [
                  ['model', t('Model')],
                  ['protocol', t('Protocol')],
                  ['provider', t('Provider')],
                  ['state', t('State')],
                ] as const
              ).map(([key, label]) => (
                <label key={key} className='min-w-0 space-y-1 text-xs'>
                  <span className='text-muted-foreground'>{label}</span>
                  <select
                    aria-label={label}
                    className='bg-background h-8 w-full min-w-0 rounded-md border px-2 text-xs'
                    value={filters[key]}
                    onChange={(event) =>
                      setFilters((current) => ({
                        ...current,
                        [key]: event.target.value,
                      }))
                    }
                  >
                    <option value=''>{t('All')}</option>
                    {[...new Set(profileFilterValues(protocolProfiles, key))]
                      .filter(Boolean)
                      .sort()
                      .map((value) => (
                        <option key={value} value={value}>
                          {value}
                        </option>
                      ))}
                  </select>
                </label>
              ))}
              <div className='flex items-end gap-2'>
                <Button
                  size='sm'
                  className='h-8'
                  onClick={() => setAppliedFilters(filters)}
                >
                  <Search className='size-3.5' />
                  {t('Search')}
                </Button>
                <Button
                  size='sm'
                  variant='outline'
                  className='h-8'
                  disabled={
                    Object.values(filters).every((value) => value === '') &&
                    Object.values(appliedFilters).every((value) => value === '')
                  }
                  onClick={() => {
                    setFilters(EMPTY_PROFILE_FILTERS)
                    setAppliedFilters(EMPTY_PROFILE_FILTERS)
                  }}
                >
                  <X className='size-3.5' />
                  {t('Clear filters')}
                </Button>
              </div>
            </div>
          </div>
          <MonitorTable
            profiles={profiles}
            canPause={isAdmin}
            onPause={(channel, duration) => pause.mutate({ channel, duration })}
          />
        </TabsContent>
        <TabsContent value='probes' className='min-w-0'>
          <ProbeTable
            rows={(details?.probeHistory ?? []).filter(
              (row) => protocol === 'all' || row.protocol === protocol
            )}
          />
          {detailQuery.isError && (
            <Button
              variant='outline'
              onClick={() => void detailQuery.refetch()}
            >
              {t('Retry')}
            </Button>
          )}
          {details?.nextCursor && (
            <Button
              variant='outline'
              onClick={() => setProbeCursor(details.nextCursor)}
            >
              {t('Next page')}
            </Button>
          )}
          {probeCursor && (
            <Button variant='ghost' onClick={() => setProbeCursor(undefined)}>
              {t('First page')}
            </Button>
          )}
        </TabsContent>
        <TabsContent value='history' className='min-w-0 space-y-3'>
          <ACUChannelHistory
            range={range}
            onRangeChange={setRange}
            profiles={protocolProfiles}
            rows={details?.history ?? []}
            cooldownIntervals={details?.cooldownIntervals ?? []}
          />
        </TabsContent>
        <TabsContent value='inventory' className='min-w-0'>
          <InventoryTable
            rows={(details?.supplyInventory ?? []).filter(
              (row) => protocol === 'all' || row.protocol === protocol
            )}
          />
        </TabsContent>
        <TabsContent value='models' className='min-w-0'>
          <ModelPoolTable
            rows={(details?.modelPool ?? [])
              .map((model) => ({
                ...model,
                profiles:
                  model.profiles ??
                  allProfiles.filter(
                    (profile) => profile.canonicalModel === model.modelId
                  ),
              }))
              .filter(
                (model) =>
                  protocol === 'all' || model.protocols.includes(protocol)
              )}
          />
        </TabsContent>
        {isRoot && (
          <TabsContent value='retail-pricing' className='min-w-0'>
            {activeTab === 'retail-pricing' && (
              <Suspense fallback={<p role='status'>{t('Loading')}</p>}>
                <ACURetailPricing />
              </Suspense>
            )}
          </TabsContent>
        )}
        {isRoot && (
          <TabsContent value='suppliers' className='min-w-0'>
            {activeTab === 'suppliers' && (
              <Suspense fallback={<p role='status'>{t('Loading')}</p>}>
                <ACUSupplierBalances />
              </Suspense>
            )}
          </TabsContent>
        )}
        {isRoot && (
          <TabsContent value='routing' className='min-w-0'>
            {activeTab === 'routing' && (
              <RouterConfigurationTab
                modelPool={details?.modelPool ?? []}
                profiles={query.data?.data?.profiles ?? []}
              />
            )}
          </TabsContent>
        )}
      </Tabs>
      <ACUProfileProbeInspector
        open={probeInspector !== null}
        profile={probeInspector?.profile ?? null}
        protocol={probeInspector?.protocol ?? null}
        loading={probeMutation.isPending}
        result={probeInspector?.result ?? null}
        requestError={probeInspector?.requestError}
        savePending={calibrationMutation.isPending}
        saveMessage={calibrationMessage}
        onOpenChange={(open) => {
          if (!open) setProbeInspector(null)
        }}
        onSaveCalibration={(input) => {
          if (!probeInspector) return
          calibrationMutation.mutate({
            executionProfileId: probeInspector.profile.executionProfileId,
            ...input,
          })
        }}
      />
      <ACUVeridropInspector
        open={veridropInspector !== null}
        profile={veridropInspector?.profile ?? null}
        protocol={veridropInspector?.protocol ?? null}
        method={veridropInspector?.method ?? 'veridrop'}
        loading={veridropMutation.isPending || gpttesticuMutation.isPending}
        result={veridropInspector?.result ?? null}
        onStart={
          veridropInspector?.method === 'gpttesticu' &&
          veridropInspector.profile &&
          selectedTokenId != null
            ? () =>
                gpttesticuMutation.mutate({
                  executionProfileId:
                    veridropInspector.profile.executionProfileId,
                  tokenId: selectedTokenId,
                })
            : undefined
        }
        requestError={veridropInspector?.requestError}
        onOpenChange={(open) => {
          if (!open) setVeridropInspector(null)
        }}
      />
    </div>
  )
}

function RouterConfigurationTab(props: {
  modelPool: ACUModelPoolEntry[]
  profiles: ACUChannelMonitorProfile[]
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const policyQuery = useQuery({
    queryKey: ['acu-global-routing-policy'],
    queryFn: getACUGlobalRoutingPolicy,
  })
  const utilityQuery = useQuery({
    queryKey: ['acu-routing-utility-config'],
    queryFn: getACURoutingUtilityConfig,
  })
  const savedPolicy = policyQuery.data
  const savedUtilityConfig = utilityQuery.data
  const [editing, setEditing] = useState(false)
  const [policyDraft, setPolicyDraft] = useState<ACUGlobalRoutingPolicy>()
  const [utilityDraft, setUtilityDraft] = useState<ACURoutingUtilityConfig>()
  const refetchSavedConfiguration = async () => {
    await Promise.all([
      queryClient.refetchQueries({
        queryKey: ['acu-global-routing-policy'],
      }),
      queryClient.refetchQueries({
        queryKey: ['acu-routing-utility-config'],
      }),
    ])
  }
  const saveMutation = useMutation({
    mutationFn: async (input: {
      policy: ACUGlobalRoutingPolicy
      utilityConfig: ACURoutingUtilityConfig
    }) => {
      let policySaved = false
      await updateACUGlobalRoutingPolicy(input.policy)
      policySaved = true
      try {
        await updateACURoutingUtilityConfig(input.utilityConfig)
      } catch (error) {
        const saveError =
          error instanceof Error ? error : new Error(String(error))
        Object.assign(saveError, { partialUpdate: policySaved })
        throw saveError
      }
    },
    onSuccess: async () => {
      await refetchSavedConfiguration()
      await queryClient.invalidateQueries({ queryKey: ['acu-model-pool'] })
      setPolicyDraft(undefined)
      setUtilityDraft(undefined)
      setEditing(false)
      toast.success(t('ACU Router configuration updated'))
    },
    onError: async (error) => {
      await refetchSavedConfiguration()
      const partialUpdate =
        error instanceof Error &&
        (error as Error & { partialUpdate?: boolean }).partialUpdate
      toast.error(
        t(
          partialUpdate
            ? 'ACU Router configuration partially updated; current server configuration reloaded'
            : 'ACU Router configuration update failed; current server configuration reloaded'
        )
      )
    },
  })
  const beginEditing = () => {
    if (!savedPolicy || !savedUtilityConfig) return
    const modelEntries = buildAvailableModelEntries(
      props.modelPool,
      props.profiles
    )
    const nextPolicy = structuredClone(savedPolicy)
    nextPolicy.modelAccess = Object.fromEntries(
      modelEntries.map((entry) => [
        entry.id,
        modelAccessFor(
          nextPolicy,
          entry.id,
          entry.hasConfiguredProfile,
          entry.autoRouteEnabled
        ),
      ])
    )
    setPolicyDraft(nextPolicy)
    setUtilityDraft(structuredClone(savedUtilityConfig))
    setEditing(true)
  }
  const cancelEditing = () => {
    setPolicyDraft(undefined)
    setUtilityDraft(undefined)
    setEditing(false)
  }
  const availableModelEntries = useMemo(
    () => buildAvailableModelEntries(props.modelPool, props.profiles),
    [props.modelPool, props.profiles]
  )
  const editingPolicy = policyDraft ?? savedPolicy
  const modelOptions = useMemo(() => {
    if (!editingPolicy) return []
    return availableModelEntries.map((entry) => ({
      ...entry,
      access: modelAccessFor(
        editingPolicy,
        entry.id,
        entry.hasConfiguredProfile,
        entry.autoRouteEnabled
      ),
    }))
  }, [availableModelEntries, editingPolicy])
  const changeModelAccess = (
    modelId: string,
    access: 'disabled' | 'explicit' | 'auto'
  ) => {
    if (!policyDraft) return
    setPolicyDraft(updateGlobalModelAccess(policyDraft, modelId, access))
  }
  const modelAccessForSave = policyDraft
    ? Object.fromEntries(
        availableModelEntries.map((entry) => [
          entry.id,
          modelAccessFor(
            policyDraft,
            entry.id,
            entry.hasConfiguredProfile,
            entry.autoRouteEnabled
          ),
        ])
      )
    : {}
  const autoModelIds = Object.entries(modelAccessForSave)
    .filter(([, access]) => access === 'auto')
    .map(([modelId]) => modelId)
  const policyToSave: ACUGlobalRoutingPolicy | undefined = policyDraft
    ? {
        ...policyDraft,
        modelAccess: modelAccessForSave,
        modelPolicy: autoModelIds.length ? 'custom_allowlist' : 'explicit_only',
        allowedModelIds: autoModelIds,
      }
    : undefined
  return (
    <div className='space-y-4'>
      <ACUExecutionProfileManager />
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div>
          <h3 className='text-sm font-semibold'>
            {t('Current saved global configuration')}
          </h3>
          <p className='text-muted-foreground text-xs'>
            {t(
              'This section reflects the latest configuration fetched from the server.'
            )}
          </p>
        </div>
        <Button
          size='sm'
          variant='outline'
          onClick={editing ? cancelEditing : beginEditing}
        >
          {editing ? t('Discard changes') : t('Edit configuration')}
        </Button>
      </div>
      {(policyQuery.isLoading || utilityQuery.isLoading) && (
        <div className='text-muted-foreground rounded border p-4 text-xs'>
          {t('Loading saved Router configuration...')}
        </div>
      )}
      {!policyQuery.isLoading &&
        !utilityQuery.isLoading &&
        savedPolicy &&
        savedUtilityConfig && (
          <section className='space-y-3 rounded border p-3 text-xs'>
            <div>
              <div className='text-muted-foreground'>
                {t('Global model access')}
              </div>
              <div className='mt-1'>
                {availableModelEntries.map((entry) => (
                  <div key={entry.id} className='flex justify-between gap-3'>
                    <span className='truncate font-mono'>{entry.id}</span>
                    <span>
                      {t(
                        modelAccessLabel(
                          modelAccessFor(
                            savedPolicy,
                            entry.id,
                            entry.hasConfiguredProfile,
                            entry.autoRouteEnabled
                          )
                        )
                      )}
                    </span>
                  </div>
                ))}
              </div>
            </div>
            <div>
              <div className='text-muted-foreground'>
                {t('Model Preference')}
              </div>
              <div className='mt-1 grid gap-x-4 gap-y-1 sm:grid-cols-2'>
                {buildCandidatePreferenceGroups(
                  props.modelPool,
                  savedUtilityConfig.defaultCandidatePreferenceScores
                ).flatMap((group) =>
                  group.candidates.map((candidate) => (
                    <div
                      key={candidate.candidateId}
                      className='flex justify-between gap-3'
                    >
                      <span className='truncate font-mono'>
                        {candidate.candidateId}
                      </span>
                      <span>
                        {savedUtilityConfig.defaultCandidatePreferenceScores[
                          candidate.candidateId
                        ] ?? 100}
                      </span>
                    </div>
                  ))
                )}
              </div>
            </div>
            <div>
              <div className='text-muted-foreground'>
                {t('Quality presets')}
              </div>
              <div className='mt-1 flex flex-wrap gap-x-4 gap-y-1'>
                {Object.entries(savedUtilityConfig.qualityPresets).map(
                  ([name, value]) => (
                    <span key={name}>
                      {name}: {value}
                    </span>
                  )
                )}
              </div>
            </div>
            <div>
              <div className='text-muted-foreground'>
                {t('Supply strategy presets')}
              </div>
              <div className='mt-1 grid gap-x-4 gap-y-1 sm:grid-cols-2'>
                {Object.entries(savedUtilityConfig.supplyPresets).map(
                  ([name, weights]) => (
                    <span key={name}>
                      {name}: {weights.cost}/{weights.speed}/
                      {weights.reliability}
                    </span>
                  )
                )}
              </div>
            </div>
          </section>
        )}
      {!policyQuery.isLoading &&
        !utilityQuery.isLoading &&
        (!savedPolicy || !savedUtilityConfig) && (
          <div className='text-destructive rounded border p-4 text-xs'>
            {t('Saved Router configuration could not be loaded.')}
          </div>
        )}
      {editing && policyDraft && utilityDraft && (
        <section className='space-y-3 rounded border p-3'>
          <h3 className='text-sm font-semibold'>
            {t('Edit global Router configuration')}
          </h3>
          <ModelAccessEditor
            options={modelOptions}
            onChange={changeModelAccess}
          />
          <RoutingUtilityEditor
            value={utilityDraft}
            modelPool={props.modelPool}
            profiles={props.profiles}
            onChange={setUtilityDraft}
          />
          <div className='flex flex-wrap gap-2'>
            <Button
              size='sm'
              disabled={saveMutation.isPending}
              onClick={() => {
                if (!policyToSave) return
                saveMutation.mutate({
                  policy: policyToSave,
                  utilityConfig: utilityDraft,
                })
              }}
            >
              {t('Save configuration')}
            </Button>
            <Button size='sm' variant='outline' onClick={cancelEditing}>
              {t('Discard changes')}
            </Button>
          </div>
        </section>
      )}
    </div>
  )
}

export function RoutingUtilityEditor(props: {
  value: ACURoutingUtilityConfig
  modelPool: ACUModelPoolEntry[]
  profiles: ACUChannelMonitorProfile[]
  onChange: (value: ACURoutingUtilityConfig) => void
}) {
  const { t } = useTranslation()
  const [candidatePreferencesOpen, setCandidatePreferencesOpen] =
    useState(false)
  const candidateGroups = useMemo(
    () =>
      buildCandidatePreferenceGroups(
        props.modelPool,
        props.value.defaultCandidatePreferenceScores
      ),
    [props.modelPool, props.value.defaultCandidatePreferenceScores]
  )
  const numberField = (
    label: string,
    value: number,
    onChange: (value: number) => void,
    min: number,
    max: number,
    step = 1
  ) => (
    <label key={label} className='space-y-1 text-xs'>
      <span className='text-muted-foreground'>{t(label)}</span>
      <input
        className='bg-background h-8 w-full rounded-md border px-2'
        type='number'
        min={min}
        max={max}
        step={step}
        value={value}
        onChange={(event) => onChange(Number(event.target.value))}
      />
    </label>
  )
  return (
    <details className='rounded border p-3'>
      <summary className='cursor-pointer text-sm font-semibold'>
        {t('ACU Routing Utility')}
      </summary>
      <div className='mt-3 space-y-4'>
        <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-4'>
          <div className='space-y-1 text-xs'>
            <div className='text-muted-foreground'>{t('Formula')}</div>
            <div className='flex h-8 items-center font-medium'>
              {t('Active Utility')}
            </div>
          </div>
          {(['economy', 'balanced', 'quality'] as const).map((preset) =>
            numberField(
              `${preset} quality bias`,
              props.value.qualityPresets[preset],
              (value) =>
                props.onChange({
                  ...props.value,
                  qualityPresets: {
                    ...props.value.qualityPresets,
                    [preset]: value,
                  },
                }),
              -100,
              100
            )
          )}
          {numberField(
            'acu-high bias offset',
            props.value.acuHighBiasOffset,
            (value) =>
              props.onChange({ ...props.value, acuHighBiasOffset: value }),
            0,
            100
          )}
          {numberField(
            'Model cost log scale',
            props.value.modelCostLogScale,
            (value) =>
              props.onChange({ ...props.value, modelCostLogScale: value }),
            0.1,
            20,
            0.1
          )}
          {numberField(
            'Profile cost log scale',
            props.value.profileCostLogScale,
            (value) =>
              props.onChange({ ...props.value, profileCostLogScale: value }),
            0.1,
            20,
            0.1
          )}
          {numberField(
            'Profile speed log scale',
            props.value.profileSpeedLogScale,
            (value) =>
              props.onChange({ ...props.value, profileSpeedLogScale: value }),
            0.1,
            20,
            0.1
          )}
        </div>
        <DifficultyWeightEditor
          bands={props.value.difficultyWeightBands ?? []}
          candidates={candidateGroups.flatMap((group) => group.candidates)}
          onChange={(difficultyWeightBands) =>
            props.onChange({ ...props.value, difficultyWeightBands })
          }
        />
        <div className='grid gap-3 lg:grid-cols-2'>
          {(
            Object.keys(props.value.supplyPresets) as Array<
              keyof typeof props.value.supplyPresets
            >
          ).map((preset) => (
            <div key={preset} className='rounded border p-2'>
              <div className='mb-2 text-xs font-medium'>{t(preset)}</div>
              <div className='grid grid-cols-3 gap-2'>
                {(['cost', 'speed', 'reliability'] as const).map((dimension) =>
                  numberField(
                    dimension,
                    props.value.supplyPresets[preset][dimension],
                    (value) =>
                      props.onChange({
                        ...props.value,
                        supplyPresets: {
                          ...props.value.supplyPresets,
                          [preset]: {
                            ...props.value.supplyPresets[preset],
                            [dimension]: value,
                          },
                        },
                      }),
                    0,
                    100
                  )
                )}
              </div>
            </div>
          ))}
        </div>
        <div className='rounded border p-2'>
          <Button
            size='sm'
            variant='ghost'
            aria-expanded={candidatePreferencesOpen}
            onClick={() => setCandidatePreferencesOpen((open) => !open)}
          >
            {t('Model Preference')}
          </Button>
          <p className='text-muted-foreground mt-2 text-xs'>
            {t(
              'These defaults apply when an API key has no candidate-specific override. API key allowlists remain hard constraints.'
            )}
          </p>
          {candidatePreferencesOpen && (
            <div className='mt-3 grid max-h-96 gap-3 overflow-y-auto pr-1 md:grid-cols-2'>
              {candidateGroups.map((group) => (
                <div
                  key={group.modelId}
                  className='space-y-1 rounded border p-2'
                >
                  <div className='truncate text-xs font-medium'>
                    {group.candidates.find(
                      (candidate) => candidate.kind === 'base'
                    )?.displayName ?? group.modelId}
                  </div>
                  {group.candidates.map((candidate) => {
                    let label = candidate.displayName
                    if (candidate.kind === 'base') {
                      label = t('Standard')
                    } else if (candidate.reasoningEffort) {
                      label = candidate.reasoningEffort
                    }
                    return (
                      <label
                        key={candidate.candidateId}
                        className='grid grid-cols-[minmax(0,1fr)_5.5rem] items-center gap-2 text-xs'
                      >
                        <span
                          className='truncate'
                          title={candidate.candidateId}
                        >
                          {label}
                        </span>
                        <input
                          aria-label={`${candidate.candidateId} ${t('Model Preference')}`}
                          className='bg-background h-8 w-full rounded-md border px-2'
                          type='number'
                          min={0}
                          max={200}
                          step={0.1}
                          value={
                            props.value.defaultCandidatePreferenceScores[
                              candidate.candidateId
                            ] ?? 100
                          }
                          onChange={(event) => {
                            const score = event.target.valueAsNumber
                            const next = {
                              ...props.value.defaultCandidatePreferenceScores,
                            }
                            if (!Number.isFinite(score) || score === 100) {
                              delete next[candidate.candidateId]
                            } else {
                              next[candidate.candidateId] = score
                            }
                            props.onChange({
                              ...props.value,
                              defaultCandidatePreferenceScores: next,
                            })
                          }}
                        />
                      </label>
                    )
                  })}
                </div>
              ))}
            </div>
          )}
        </div>
        <details className='rounded border p-2'>
          <summary className='cursor-pointer text-xs font-medium'>
            {t('Latency and reliability')}
          </summary>
          <div className='mt-2 grid gap-2 sm:grid-cols-2 lg:grid-cols-4'>
            {numberField(
              'Latency window hours',
              props.value.latency.windowHours,
              (value) =>
                props.onChange({
                  ...props.value,
                  latency: { ...props.value.latency, windowHours: value },
                }),
              1,
              168
            )}
            {numberField(
              'Long context threshold',
              props.value.latency.longContextThresholdTokens,
              (value) =>
                props.onChange({
                  ...props.value,
                  latency: {
                    ...props.value.latency,
                    longContextThresholdTokens: value,
                  },
                }),
              1,
              1000000
            )}
            {numberField(
              'Latency minimum samples',
              props.value.latency.minimumSamples,
              (value) =>
                props.onChange({
                  ...props.value,
                  latency: { ...props.value.latency, minimumSamples: value },
                }),
              3,
              1000
            )}
            {numberField(
              'Unknown latency multiplier',
              props.value.latency.unknownLatencyMultiplier,
              (value) =>
                props.onChange({
                  ...props.value,
                  latency: {
                    ...props.value.latency,
                    unknownLatencyMultiplier: value,
                  },
                }),
              1,
              5,
              0.1
            )}
            {numberField(
              'Reliability window hours',
              props.value.reliability.windowHours,
              (value) =>
                props.onChange({
                  ...props.value,
                  reliability: {
                    ...props.value.reliability,
                    windowHours: value,
                  },
                }),
              1,
              168
            )}
            {numberField(
              'Reliability minimum samples',
              props.value.reliability.minimumSamples,
              (value) =>
                props.onChange({
                  ...props.value,
                  reliability: {
                    ...props.value.reliability,
                    minimumSamples: value,
                  },
                }),
              3,
              1000
            )}
            {numberField(
              'Unknown reliability default',
              props.value.reliability.unknownDefault,
              (value) =>
                props.onChange({
                  ...props.value,
                  reliability: {
                    ...props.value.reliability,
                    unknownDefault: value,
                  },
                }),
              0.5,
              0.95,
              0.01
            )}
            {numberField(
              'Degraded reliability multiplier',
              props.value.reliability.degradedMultiplier,
              (value) =>
                props.onChange({
                  ...props.value,
                  reliability: {
                    ...props.value.reliability,
                    degradedMultiplier: value,
                  },
                }),
              0.5,
              1,
              0.01
            )}
          </div>
        </details>
      </div>
    </details>
  )
}

function modelAccessLabel(access: ACUModelAccess) {
  if (access === 'auto') return 'Auto + explicit'
  if (access === 'explicit') return 'Explicit only'
  return 'Disabled'
}

function ModelAccessEditor(props: {
  options: Array<GlobalModelOption & { access: ACUModelAccess }>
  onChange: (modelId: string, access: ACUModelAccess) => void
}) {
  const { t } = useTranslation()
  return (
    <div className='space-y-2 rounded border p-2'>
      <div className='text-xs font-medium'>{t('Allowed models')}</div>
      <p className='text-muted-foreground text-xs'>
        {t(
          'Disabled models are hidden from external model lists. Explicit-only models can be called by name but are excluded from ACU Auto.'
        )}
      </p>
      <div className='max-h-64 space-y-1 overflow-y-auto'>
        {props.options.map((option) => (
          <label
            key={option.id}
            className='flex items-center justify-between gap-3 text-xs'
          >
            <span className='min-w-0 truncate font-mono'>
              {option.id}
              {!option.hasConfiguredProfile && (
                <span className='text-muted-foreground'>
                  {' '}
                  · {t('no usable Profile')}
                </span>
              )}
            </span>
            <select
              className='bg-background h-7 shrink-0 rounded border px-1.5'
              aria-label={option.id}
              value={option.access}
              disabled={!option.hasConfiguredProfile}
              onChange={(event) =>
                props.onChange(option.id, event.target.value as ACUModelAccess)
              }
            >
              <option value='disabled'>{t('Disabled')}</option>
              <option value='explicit'>{t('Explicit only')}</option>
              <option value='auto' disabled={!option.autoRouteEnabled}>
                {t('Auto + explicit')}
              </option>
            </select>
          </label>
        ))}
      </div>
    </div>
  )
}

function ProbeTable({ rows }: { rows: ACUProbeHistoryRow[] }) {
  const { t } = useTranslation()
  return (
    <div className='max-w-full overflow-x-auto rounded border'>
      <table className='w-full min-w-[1100px] text-left text-xs'>
        <thead className='bg-muted/50'>
          <tr>
            {[
              'Started',
              'Model',
              'Upstream protocol',
              'Provider / Channel',
              'Result',
              'HTTP',
              'Actual model',
              'Usage',
              'Latency',
              'Cost',
              'Error',
            ].map((label) => (
              <th key={label} className='px-3 py-2 font-medium'>
                {t(label)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr
              key={`${row.execution_profile_id}:${row.started_at}:${row.channel_id}:${row.status}`}
              className='border-t align-top'
            >
              <td className='px-3 py-2'>{time(row.started_at)}</td>
              <td className='px-3 py-2 font-medium'>
                {row.canonical_model_id}
              </td>
              <td className='px-3 py-2'>{protocolLabel(row.protocol, t)}</td>
              <td className='px-3 py-2'>
                <div>{row.provider_id}</div>
                <div className='text-muted-foreground'>{row.channel_id}</div>
              </td>
              <td className='px-3 py-2'>
                <Badge
                  variant={
                    row.status === 'success' ? 'secondary' : 'destructive'
                  }
                >
                  {monitorStateLabel(row.status, t)}
                </Badge>
              </td>
              <td className='px-3 py-2'>{row.http_status ?? 'n/a'}</td>
              <td className='px-3 py-2'>{row.actual_model || 'n/a'}</td>
              <td className='px-3 py-2'>
                {row.usage_trusted ? t('trusted') : t('untrusted')}
              </td>
              <td className='px-3 py-2'>{ms(row.latency_ms ?? undefined)}</td>
              <td className='px-3 py-2'>
                ¥{Number(row.cost_cny || 0).toFixed(4)}
              </td>
              <td
                className='max-w-56 truncate px-3 py-2'
                title={row.error_class || ''}
              >
                {row.error_class || t('none')}
              </td>
            </tr>
          ))}
          {rows.length === 0 && (
            <tr>
              <td
                colSpan={11}
                className='text-muted-foreground px-3 py-8 text-center'
              >
                {t('No probe records in this range')}
              </td>
            </tr>
          )}
        </tbody>
      </table>
    </div>
  )
}

function ModelPoolTable({ rows }: { rows: ACUModelPoolEntry[] }) {
  const { t } = useTranslation()
  return (
    <div className='max-w-full overflow-x-auto rounded border'>
      <table className='w-full min-w-[1120px] text-left text-xs'>
        <thead className='bg-muted/50'>
          <tr>
            {[
              'Model',
              'Vendor / Tier',
              'Protocol',
              'Verification',
              'Profiles',
              'Providers',
              'Best / Backup Channel',
              'Multiplier',
              'Auto Route',
              'Exclusion Reason',
            ].map((label) => (
              <th key={label} className='px-3 py-2 font-medium'>
                {t(label)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((model) => (
            <tr key={model.modelId} className='border-t align-top'>
              <td className='px-3 py-2.5'>
                <details>
                  <summary className='cursor-pointer font-medium'>
                    {model.modelId}
                  </summary>
                  <div className='text-muted-foreground mt-2 space-y-1 pl-3'>
                    {model.profiles.map((profile) => (
                      <div key={profile.executionProfileId}>
                        {profile.provider} · {profile.channel} ·{' '}
                        {monitorStateLabel(profile.routingEligibility, t)}
                        {profile.requiresFreshProbe && (
                          <>
                            {' '}
                            · {t('Probe')}{' '}
                            {monitorStateLabel(profile.probeFreshness, t)} /{' '}
                            {monitorStateLabel(
                              profile.probeStatus || 'none',
                              t
                            )}
                          </>
                        )}
                      </div>
                    ))}
                  </div>
                </details>
              </td>
              <td className='px-3 py-2.5'>
                {model.vendor} · {model.capabilityTier}
              </td>
              <td className='px-3 py-2.5'>
                {model.protocols
                  .map((value) => protocolLabel(value, t))
                  .join(', ')}
              </td>
              <td className='px-3 py-2.5'>
                {monitorStateLabel(model.verificationStatus, t)}
              </td>
              <td className='px-3 py-2.5'>
                {model.activeProfileCount} active / {model.healthyProfileCount}{' '}
                healthy
              </td>
              <td className='px-3 py-2.5'>{model.independentProviderCount}</td>
              <td className='px-3 py-2.5'>
                {model.currentBestChannel || 'n/a'}
                <div className='text-muted-foreground'>
                  {model.backupChannel || 'n/a'}
                </div>
              </td>
              <td className='px-3 py-2.5'>
                {formatMultiplier(model.currentMultiplier) ?? 'n/a'}
              </td>
              <td className='px-3 py-2.5'>
                {model.autoRouteEnabled ? t('Enabled') : t('Disabled')}
              </td>
              <td className='px-3 py-2.5'>
                {model.exclusionReason || t('None')}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function MonitorLatencyCell(props: {
  profile: ACUChannelMonitorProfile
  t: ReturnType<typeof useTranslation>['t']
}) {
  if (props.profile.fullPoolProbeLatencyP50Ms) {
    return (
      <>
        <div className='font-medium'>
          Full Probe P50 {ms(props.profile.fullPoolProbeLatencyP50Ms)}
        </div>
        <div className='text-muted-foreground'>
          P90 {ms(props.profile.fullPoolProbeLatencyP90Ms)}
        </div>
      </>
    )
  }
  if (props.profile.p50FirstModelEventLatencyMs) {
    return (
      <>
        <div className='font-medium'>
          Production P50 {ms(props.profile.p50FirstModelEventLatencyMs)}
        </div>
        <div className='text-muted-foreground'>
          P95 {ms(props.profile.p95FirstModelEventLatencyMs)}
        </div>
      </>
    )
  }
  return <span className='text-muted-foreground'>{props.t('No samples')}</span>
}

export function MonitorTable(props: {
  profiles: ACUChannelMonitorProfile[]
  canPause: boolean
  onPause: (channel: string, duration: 30 | 120) => void
}) {
  const { t } = useTranslation()
  return (
    <div className='max-w-full overflow-x-auto rounded border'>
      <table className='w-full min-w-[1140px] text-left text-xs'>
        <thead className='bg-muted/50'>
          <tr>
            {[
              'Model',
              'Upstream protocol',
              'Provider / Channel',
              'Current status',
              ...(props.canPause ? ['Global weight / Routing score'] : []),
              'Production usage',
              ...(props.canPause ? ['Estimated supplier cash cost'] : []),
              'Response speed',
              'Latest verification',
              ...(props.canPause ? ['Actions'] : []),
            ].map((label) => (
              <th key={label} className='px-3 py-2 font-medium'>
                {t(label)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {props.profiles.map((profile) => (
            <tr key={profile.executionProfileId} className='border-t align-top'>
              <td className='px-3 py-2'>
                <div className='font-medium'>{profile.canonicalModel}</div>
                {props.canPause && (
                  <details className='text-muted-foreground mt-1 max-w-64'>
                    <summary className='cursor-pointer'>
                      {t('Operations detail')}
                    </summary>
                    <div className='mt-1 space-y-1 break-words'>
                      <div className='font-mono text-[10px]'>
                        {profile.executionProfileId}
                      </div>
                      <div>
                        {t('Profile Preference')}:{' '}
                        {profile.profilePreferenceScore == null
                          ? t('n/a')
                          : `${profile.profilePreferenceScore} · ${
                              formatMultiplier(
                                profile.profilePreferenceMultiplier,
                                '×'
                              ) ?? t('n/a')
                            }`}
                      </div>
                      <div>
                        {t('Channel billing multiplier')}:{' '}
                        {formatMultiplier(profile.multiplier) ?? t('n/a')}
                      </div>
                      <div>
                        {t('Last error')}:{' '}
                        {
                          monitorReason(
                            profile.lastError || profile.statusReason,
                            t
                          ).title
                        }
                        <div className='mt-0.5'>
                          {
                            monitorReason(
                              profile.lastError || profile.statusReason,
                              t
                            ).description
                          }
                        </div>
                        <div className='font-mono text-[10px]'>
                          {
                            monitorReason(
                              profile.lastError || profile.statusReason,
                              t
                            ).code
                          }
                        </div>
                      </div>
                    </div>
                  </details>
                )}
              </td>
              <td className='px-3 py-2'>
                {profile.protocol
                  .map((value) => protocolLabel(value, t))
                  .join(', ')}
                {profile.executableProtocols && (
                  <div className='text-muted-foreground text-xs'>
                    {t('Client protocols')}:{' '}
                    {profile.executableProtocols
                      .map((value) => protocolLabel(value, t))
                      .join(', ')}
                  </div>
                )}
              </td>
              <td className='px-3 py-2'>
                <div>{profile.provider}</div>
                <div className='text-muted-foreground'>{profile.channel}</div>
              </td>
              <td className='px-3 py-2'>
                <Badge
                  variant={stateTone(
                    monitorProfileEligible(profile) ? 'healthy' : profile.state
                  )}
                >
                  {monitorStateLabel(
                    monitorProfileEligible(profile)
                      ? 'eligible'
                      : profile.state,
                    t
                  )}
                </Badge>
                <div className='text-muted-foreground mt-1 max-w-52'>
                  {
                    monitorReason(profile.statusReason || profile.lastError, t)
                      .title
                  }
                </div>
              </td>
              {props.canPause && (
                <td className='px-3 py-2 tabular-nums'>
                  <div>
                    <span className='text-muted-foreground'>
                      {t('Global weight')}:{' '}
                    </span>
                    <span className='font-medium'>{profile.routingWeight}</span>
                  </div>
                  <div className='mt-1'>
                    <span className='text-muted-foreground'>
                      {t('Routing score')}:{' '}
                    </span>
                    {profile.profileUtility == null
                      ? t('Not scored')
                      : `${profile.profileUtility.toFixed(3)} · #${profile.profileRank ?? '?'}/${profile.profileCandidateCount ?? '?'}`}
                  </div>
                </td>
              )}
              <td className='px-3 py-2'>
                {profile.requestCount > 0 ? (
                  <>
                    <div className='font-medium'>
                      {profile.successCount} / {profile.requestCount}{' '}
                      {t('successful')}
                    </div>
                    <div className='text-muted-foreground'>
                      {t('Success rate')}{' '}
                      {(
                        (profile.successCount / profile.requestCount) *
                        100
                      ).toFixed(1)}
                      %
                    </div>
                  </>
                ) : (
                  <span className='text-muted-foreground'>
                    {t('No production traffic')}
                  </span>
                )}
              </td>
              {props.canPause && (
                <td className='px-3 py-2'>
                  {profile.profileCost == null ? (
                    <span className='text-muted-foreground'>
                      {t('Price pending verification')}
                    </span>
                  ) : (
                    <div className='font-medium'>
                      {t('Estimated supplier cash cost ¥{{cost}} per request', {
                        cost:
                          formatListDecimal(profile.profileCost) ?? t('n/a'),
                      })}
                      <p className='text-muted-foreground mt-1 font-normal'>
                        {t(
                          'Supplier cash cost estimate, not the user retail price.'
                        )}
                      </p>
                    </div>
                  )}
                </td>
              )}
              <td className='px-3 py-2'>
                <MonitorLatencyCell profile={profile} t={t} />
              </td>
              <td className='px-3 py-2'>
                <div>{monitorStateLabel(profile.probeStatus || 'none', t)}</div>
                <div className='text-muted-foreground mt-1'>
                  {profile.lastProbeAt
                    ? new Date(profile.lastProbeAt).toLocaleString()
                    : t('Never verified')}
                </div>
                <div
                  className='text-muted-foreground'
                  title={t(
                    'A fresh Probe only means a recent check ran; it does not mean the check passed.'
                  )}
                >
                  {monitorStateLabel(profile.probeFreshness || 'stale', t)}
                </div>
              </td>
              {props.canPause && (
                <td className='px-3 py-2'>
                  <div className='flex gap-1'>
                    <Button
                      size='sm'
                      variant='outline'
                      onClick={() => props.onPause(profile.channel, 30)}
                    >
                      30m
                    </Button>
                    <Button
                      size='sm'
                      variant='outline'
                      onClick={() => props.onPause(profile.channel, 120)}
                    >
                      2h
                    </Button>
                  </div>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function InventoryTable(props: { rows: Array<Record<string, unknown>> }) {
  const { t } = useTranslation()
  return (
    <div className='max-w-full overflow-x-auto rounded border'>
      <table className='w-full min-w-[900px] text-left text-xs'>
        <thead className='bg-muted/50'>
          <tr>
            {[
              'Provider',
              'Channel',
              'Endpoint',
              'Protocol candidates',
              'Models',
              'Verification',
              'Protocol verified',
              'Routing',
              'Profiles',
              'Rejection',
            ].map((label) => (
              <th key={label} className='px-3 py-2 font-medium'>
                {t(label)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {props.rows.map((row, index) => {
            const model = String(row.canonicalModel ?? '')
            const protocol = String(row.protocol ?? 'undetermined')
            return (
              <tr
                key={`${String(row.channelId ?? index)}:${model}:${protocol}`}
                className='border-t'
              >
                <td className='px-3 py-2'>{String(row.providerId ?? '')}</td>
                <td className='px-3 py-2 font-medium'>
                  {String(row.channelId ?? '')}
                </td>
                <td className='px-3 py-2'>{String(row.endpointHost ?? '')}</td>
                <td className='px-3 py-2'>{protocol}</td>
                <td className='max-w-96 px-3 py-2'>
                  {model || t('no canonical match')}
                </td>
                <td className='px-3 py-2'>
                  {String(row.discoveryStatus ?? 'not_discovered')} /{' '}
                  {row.modelListVerified ? t('verified') : t('unverified')}
                </td>
                <td className='px-3 py-2'>
                  {row.protocolVerified ? t('verified') : t('unverified')}
                </td>
                <td className='px-3 py-2'>
                  {String(row.verificationState ?? 'inventory_only')}
                </td>
                <td className='px-3 py-2'>
                  {Array.isArray(row.activeExecutionProfileIds)
                    ? row.activeExecutionProfileIds.join(', ')
                    : t('none')}
                </td>
                <td className='px-3 py-2'>
                  {String(row.rejectionReason ?? t('none'))}
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
