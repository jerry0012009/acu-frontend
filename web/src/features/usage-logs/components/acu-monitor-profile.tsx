import { useInfiniteQuery } from '@tanstack/react-query'
import { Activity, ChevronDown, Pencil, Save, X } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Switch } from '@/components/ui/switch'
import { publicChannelAlias } from '@/features/acu/lib/public-channel-alias'
import { formatMultiplier } from '@/lib/format'

import {
  getACUChannelMonitor,
  type ACUChannelMonitorProfile,
  type ACUGlobalRoutingPolicy,
  type ACUProbeTimelineRange,
  type ACUTokenProfileRoutingScope,
} from '../api'
import {
  buildProbeBuckets,
  classifyProbeBucket,
  formatProbeResult,
  probeBucketTitle,
  probeTimelineSpec,
} from './acu-channel-health-model'
import { modelAccessFor } from './acu-global-routing-policy'
import { StatusTimeline } from './acu-health-timeline'
import {
  monitorProfileEligible,
  monitorReason,
  monitorStateLabel,
  profileLatencyDisplay,
  protocolCompactLabel,
  protocolLabel,
} from './acu-monitor-presentation'
import type { ProbeBarCell } from './acu-probe-bar-model'
import { ACUProbeBar } from './acu-probe-bars'
import { ACUProfileScoreDetails } from './acu-profile-score-details'
import { ACUTokenProfileWeight } from './acu-token-profile-weight'

type Profile = ACUChannelMonitorProfile
type SaveResult = void | Promise<unknown>

export type ACUMonitorProfileActions = {
  tokenProfileActions?: {
    tokenName: string
    maskedKey: string
    scope?: ACUTokenProfileRoutingScope
    isPending: (id: string) => boolean
    onToggle: (profile: Profile, enabled: boolean) => SaveResult
    onSetWeight?: (profile: Profile, weight: number) => SaveResult
    onInheritWeight?: (profile: Profile) => SaveResult
    onApply?: (
      modelId: string,
      states: Record<string, boolean>
    ) => Promise<unknown>
  }
  profileNoteActions?: {
    isPending: (id: string) => boolean
    onEdit: (profile: Profile, note: string) => SaveResult
  }
  profileActions?: {
    isProbePending: (id: string) => boolean
    onProbe: (profile: Profile, protocol: string) => void
  }
  globalProfileActions?: {
    policy?: ACUGlobalRoutingPolicy
    isTogglePending: (id: string) => boolean
    onToggleRouting: (profile: Profile, enabled: boolean) => void
    onSetWeight: (profile: Profile, weight: number) => Promise<unknown>
  }
  priceRangeActions?: {
    scope: Pick<
      ACUTokenProfileRoutingScope,
      'globalProfileIds' | 'effectiveProfileIds'
    >
    pending: boolean
    targetLabel: string
    currentRangeLabel?: string
    onApply: (
      modelId: string,
      states: Record<string, boolean>
    ) => Promise<unknown>
  }
  veridropActions?: {
    isPending: (id: string) => boolean
    onCheck: (profile: Profile, protocol: string) => void
  }
  gpttesticuActions?: {
    isPending: (id: string) => boolean
    onCheck: (profile: Profile) => void
    onStart: (profile: Profile) => void
  }
}

export function ACUMonitorProfile(
  props: ACUMonitorProfileActions & {
    profile: Profile
    showModel?: boolean
    showDiagnostics?: boolean
    probeRange?: ACUProbeTimelineRange
    probeBarCells?: ProbeBarCell[]
    monitorProtocol?: Parameters<typeof getACUChannelMonitor>[4]
  }
) {
  const { t } = useTranslation()
  const profile = props.profile
  const id = profile.executionProfileId
  const channelAlias = publicChannelAlias(profile.provider, profile.channel)
  const token = props.tokenProfileActions
  const scope = token?.scope
  const allowed = scope?.globalProfileIds.includes(id) ?? false
  const enabled = scope?.effectiveProfileIds.includes(id) ?? false
  const tokenPending = token?.isPending(id) ?? false
  const [editing, setEditing] = useState(false)
  const [note, setNote] = useState('')
  const [noteError, setNoteError] = useState('')
  const [noteSaved, setNoteSaved] = useState(false)
  const [toggleMessage, setToggleMessage] = useState('')
  const [toggleError, setToggleError] = useState(false)
  const [detailsOpen, setDetailsOpen] = useState(false)
  const [globalWeightDraft, setGlobalWeightDraft] = useState<string | null>(
    null
  )
  const [globalWeightMessage, setGlobalWeightMessage] = useState('')
  const [globalWeightError, setGlobalWeightError] = useState(false)
  const notePending = props.profileNoteActions?.isPending(id) ?? false
  const latency = profileLatencyDisplay(profile, t)
  const eligible = profile.routingEnabled && monitorProfileEligible(profile)
  const policy = props.globalProfileActions?.policy
  const modelExposed =
    policy &&
    modelAccessFor(
      policy,
      profile.canonicalModel,
      true,
      profile.routingEnabled
    ) !== 'disabled'
  const protocol = profile.protocol[0]
  const checking =
    props.profileActions?.isProbePending(id) ||
    props.veridropActions?.isPending(id) ||
    props.gpttesticuActions?.isPending(id)
  let status = profile.state
  if (!profile.routingEnabled) status = 'disabled'
  else if (eligible) status = 'eligible'

  return (
    <article
      className='min-w-0 border-t px-3 py-4 first:border-t-0 sm:px-4'
      aria-label={publicChannelAlias(profile.provider, profile.channel)}
    >
      <div className='grid min-w-0 items-start gap-3 xl:grid-cols-[minmax(12rem,1.5fr)_minmax(15rem,1fr)_minmax(19rem,1.2fr)]'>
        <div className='min-w-0 space-y-1'>
          <div className='text-sm font-medium break-words'>
            {props.showDiagnostics || !props.showModel
              ? channelAlias
              : profile.canonicalModel}
            {props.showDiagnostics && (
              <span className='text-muted-foreground font-mono text-xs font-normal break-all'>
                {' · '}
                {id}
              </span>
            )}
          </div>
          <div
            className='text-muted-foreground flex min-w-0 items-center gap-1 overflow-hidden text-xs whitespace-nowrap'
            title={`${t('Native probe protocol')}: ${profile.protocol.map((value) => protocolLabel(value, t)).join(' · ')} · ${t('Ingress protocols')}: ${(profile.executableProtocols ?? profile.protocol).map((value) => protocolLabel(value, t)).join(' · ')}`}
          >
            <span className='shrink-0'>{t('Protocols')}:</span>
            <span className='truncate'>
              {t('Native')}{' '}
              {profile.protocol.map(protocolCompactLabel).join(' · ')}
              {' · '}
              {t('Ingress')}{' '}
              {(profile.executableProtocols ?? profile.protocol)
                .map(protocolCompactLabel)
                .join(' · ')}
            </span>
          </div>
          {props.showDiagnostics && (
            <div className='text-muted-foreground text-xs wrap-anywhere'>
              {t('Rank')}:{' '}
              {profile.profileRank == null
                ? t('Not scored')
                : `#${profile.profileRank}/${profile.profileCandidateCount ?? '?'}`}
              {profile.profileRankProtocol &&
                ` · ${protocolLabel(profile.profileRankProtocol, t)}`}
            </div>
          )}
          {editing ? (
            <form
              className='flex min-w-0 flex-wrap items-center gap-1'
              onSubmit={async (event) => {
                event.preventDefault()
                if (notePending) return
                setNoteError('')
                try {
                  await props.profileNoteActions?.onEdit(profile, note)
                  setEditing(false)
                  setNoteSaved(true)
                } catch (error) {
                  setNoteError(
                    error instanceof Error
                      ? error.message
                      : t('Profile note update failed')
                  )
                }
              }}
            >
              <input
                autoFocus
                aria-label={t('Public note visible to users')}
                maxLength={500}
                className='bg-background h-8 min-w-0 flex-1 rounded border px-2 text-xs'
                value={note}
                disabled={notePending}
                onChange={(event) => setNote(event.target.value)}
              />
              <Button
                size='icon-sm'
                variant='ghost'
                type='submit'
                disabled={notePending}
                title={t('Save note')}
                aria-label={t('Save note')}
              >
                <Save />
              </Button>
              <Button
                size='icon-sm'
                variant='ghost'
                type='button'
                disabled={notePending}
                title={t('Cancel')}
                aria-label={t('Cancel')}
                onClick={() => setEditing(false)}
              >
                <X />
              </Button>
              {noteError && (
                <p role='alert' className='text-destructive w-full text-xs'>
                  {noteError}
                </p>
              )}
            </form>
          ) : (
            <div className='flex min-w-0 items-start gap-1 text-xs'>
              <span className='text-muted-foreground min-w-0 break-words'>
                {profile.publicNote || t('No public note')}
              </span>
              {props.profileNoteActions && (
                <Button
                  size='icon-xs'
                  variant='ghost'
                  title={t('Edit public note')}
                  aria-label={t('Edit public note')}
                  onClick={() => {
                    setNote(profile.publicNote ?? '')
                    setNoteError('')
                    setNoteSaved(false)
                    setEditing(true)
                  }}
                >
                  <Pencil />
                </Button>
              )}
              {noteSaved && (
                <span role='status' className='text-muted-foreground'>
                  {t('Saved')}
                </span>
              )}
            </div>
          )}
        </div>
        <div
          className={`grid gap-2 text-xs ${props.showDiagnostics ? 'grid-cols-2 sm:grid-cols-4' : 'grid-cols-3'}`}
        >
          {props.showDiagnostics && (
            <div>
              <div className='text-muted-foreground'>
                {t('Official API cost multiplier')}
              </div>
              <div className='mt-1 font-medium tabular-nums'>
                {profile.supplierCostFactor == null
                  ? t('No price data')
                  : (formatMultiplier(profile.supplierCostFactor, '×') ??
                    t('No price data'))}
              </div>
              <p className='text-muted-foreground mt-1'>
                {t('Not the user model multiplier.')}
              </p>
            </div>
          )}
          <div>
            <div className='text-muted-foreground'>
              {t('Relative to official price')}
            </div>
            <div className='mt-1 font-medium tabular-nums'>
              {formatMultiplier(profile.effectivePriceMultiplier, '×') ??
                t('No price data')}
            </div>
          </div>
          <div>
            <div className='text-muted-foreground'>{t('Response latency')}</div>
            <div className='mt-1 font-medium' title={latency.source}>
              {latency.value}
            </div>
          </div>
          <div>
            <div className='text-muted-foreground'>{t('Status')}</div>
            <div className='mt-1'>
              <StatusBadge
                copyable={false}
                variant={eligible ? 'success' : 'neutral'}
                label={monitorStateLabel(status, t)}
              />
            </div>
          </div>
        </div>
        {token && (
          <div className='min-w-0 space-y-2'>
            <div className='flex flex-wrap items-center gap-2 text-xs'>
              <Switch
                size='sm'
                aria-label={t('Enable for this API key')}
                checked={enabled}
                disabled={
                  !scope ||
                  !allowed ||
                  tokenPending ||
                  (enabled && scope.effectiveProfileIds.length === 1)
                }
                onCheckedChange={async (checked) => {
                  setToggleMessage('')
                  setToggleError(false)
                  try {
                    await token.onToggle(profile, checked)
                    setToggleMessage(t('Saved'))
                  } catch (error) {
                    setToggleError(true)
                    setToggleMessage(
                      error instanceof Error
                        ? error.message
                        : t('API key routing update failed')
                    )
                  }
                }}
              />
              <span>
                {t('This API key')}: {enabled ? t('Enabled') : t('Disabled')}
              </span>
              {!allowed && scope && (
                <span className='text-muted-foreground'>
                  {t('Disabled globally')}
                </span>
              )}
              {tokenPending && <span role='status'>{t('Saving...')}</span>}
              {!tokenPending && toggleMessage && (
                <span
                  role={toggleError ? 'alert' : 'status'}
                  className={
                    toggleError ? 'text-destructive' : 'text-muted-foreground'
                  }
                >
                  {toggleMessage}
                </span>
              )}
            </div>
            {scope && allowed && token.onSetWeight && token.onInheritWeight && (
              <ACUTokenProfileWeight
                key={`${scope.tokenId}:${id}`}
                profile={profile}
                scope={scope}
                pending={tokenPending}
                onSetWeight={token.onSetWeight}
                onInheritWeight={token.onInheritWeight}
              />
            )}
          </div>
        )}
      </div>
      <div
        role='group'
        aria-label={t('Profile actions')}
        className='mt-3 flex flex-wrap items-start gap-3'
      >
        {(props.profileActions ||
          props.veridropActions ||
          props.gpttesticuActions) && (
          <DropdownMenu>
            <DropdownMenuTrigger
              render={<Button size='sm' variant='ghost' />}
              disabled={checking}
            >
              <Activity className='size-3.5' />
              {checking ? t('Checking...') : t('Diagnostics')}
              <ChevronDown className='size-3.5' />
            </DropdownMenuTrigger>
            <DropdownMenuContent className='w-48'>
              {props.profileActions && (
                <DropdownMenuItem
                  disabled={!protocol}
                  onClick={() =>
                    props.profileActions?.onProbe(profile, protocol)
                  }
                >
                  {t('Probe test')}
                </DropdownMenuItem>
              )}
              {props.veridropActions && (
                <DropdownMenuItem
                  disabled={!protocol}
                  onClick={() =>
                    props.veridropActions?.onCheck(profile, protocol)
                  }
                >
                  {t('Veridrop')}
                </DropdownMenuItem>
              )}
              {props.gpttesticuActions && (
                <DropdownMenuItem
                  disabled={!profile.protocol.includes('responses')}
                  onClick={() => props.gpttesticuActions?.onCheck(profile)}
                >
                  {t('SVG behavior')}
                </DropdownMenuItem>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
        {props.globalProfileActions && (
          <div className='ml-auto flex min-w-0 flex-wrap items-center gap-2 text-xs'>
            <span className='text-muted-foreground'>{t('Global routing')}</span>
            <Switch
              size='sm'
              aria-label={t('Global routing')}
              checked={profile.routingEnabled}
              disabled={
                !modelExposed || props.globalProfileActions.isTogglePending(id)
              }
              onCheckedChange={(checked) => {
                if (
                  !window.confirm(
                    [
                      t(
                        checked
                          ? 'Enable this Profile for global routing?'
                          : 'Disable this Profile from global routing?'
                      ),
                      `${t('Line')}: ${profile.channel}`,
                      `${t('Official API cost multiplier')}: ${profile.supplierCostFactor == null ? t('No price data') : formatMultiplier(profile.supplierCostFactor, '×')}`,
                      `${t('Note')}: ${profile.publicNote || t('No public note')}`,
                      `${t('Execution Profile ID')}: ${profile.executionProfileId}`,
                    ].join('\n')
                  )
                ) {
                  return
                }
                props.globalProfileActions?.onToggleRouting(profile, checked)
              }}
            />
            <span>{profile.routingEnabled ? t('Enabled') : t('Disabled')}</span>
            <form
              className='flex items-center gap-1'
              onSubmit={async (event) => {
                event.preventDefault()
                const weight = Number(globalWeightDraft)
                if (
                  globalWeightDraft === null ||
                  !Number.isFinite(weight) ||
                  weight < 0 ||
                  weight > 500
                ) {
                  setGlobalWeightError(true)
                  setGlobalWeightMessage(
                    t('Profile weight must be from 0 to 500')
                  )
                  return
                }
                setGlobalWeightError(false)
                setGlobalWeightMessage(t('Saving...'))
                try {
                  await props.globalProfileActions?.onSetWeight(profile, weight)
                  setGlobalWeightDraft(null)
                  setGlobalWeightMessage(t('Saved'))
                } catch (error) {
                  setGlobalWeightError(true)
                  setGlobalWeightMessage(
                    error instanceof Error
                      ? error.message
                      : t('Global routing update failed')
                  )
                }
              }}
            >
              <label className='flex items-center gap-1'>
                <span>{t('Global weight')}</span>
                <input
                  aria-label={t('Global weight')}
                  className='bg-background h-7 w-16 rounded border px-1.5 tabular-nums'
                  type='number'
                  min={0}
                  max={500}
                  step={0.1}
                  value={globalWeightDraft ?? String(profile.routingWeight)}
                  disabled={props.globalProfileActions.isTogglePending(id)}
                  onChange={(event) => {
                    setGlobalWeightDraft(event.target.value)
                    setGlobalWeightMessage('')
                  }}
                />
              </label>
              <Button
                size='icon-sm'
                variant='ghost'
                type='submit'
                title={t('Save weight')}
                aria-label={t('Save weight')}
                disabled={
                  props.globalProfileActions.isTogglePending(id) ||
                  globalWeightDraft === null
                }
              >
                <Save />
              </Button>
              {globalWeightMessage && (
                <span
                  role={globalWeightError ? 'alert' : 'status'}
                  className={
                    globalWeightError
                      ? 'text-destructive'
                      : 'text-muted-foreground'
                  }
                >
                  {globalWeightMessage}
                </span>
              )}
            </form>
          </div>
        )}
        <Button
          size='sm'
          variant='ghost'
          aria-expanded={detailsOpen}
          onClick={() => setDetailsOpen((open) => !open)}
        >
          {t('Details')}
          <ChevronDown
            className={`size-3.5 transition-transform ${detailsOpen ? 'rotate-180' : ''}`}
          />
        </Button>
      </div>
      {props.probeBarCells && (
        <div className='mt-2'>
          <ACUProbeBar
            cells={props.probeBarCells}
            range={props.probeRange ?? '48h'}
          />
        </div>
      )}
      {!props.probeBarCells &&
        (!props.monitorProtocol ||
          profile.probeBuckets?.some((bucket) => bucket.totalCount > 0)) && (
          <div className='mt-2'>
            <StatusTimeline
              label={`${t('Probe')} · ${props.probeRange ?? '48h'}`}
              buckets={(profile.probeBuckets ?? []).map((bucket) => ({
                key: bucket.bucket,
                tone: classifyProbeBucket(bucket),
                title: probeBucketTitle(bucket),
              }))}
            />
          </div>
        )}
      {detailsOpen && (
        <div className='mt-3 space-y-3 text-xs'>
          {props.showDiagnostics && (
            <>
              <div className='text-muted-foreground font-mono text-[11px] break-all'>
                {profile.provider} · {profile.channel} · {id}
              </div>
              <ACUProfileScoreDetails profile={profile} />
              <div>
                {t('Routing score')}:{' '}
                {profile.profileUtility?.toFixed(3) ?? t('Not scored')}
              </div>
              <div>
                {t('Multiplier')}:{' '}
                {profile.multiplier == null
                  ? t('n/a')
                  : formatMultiplier(profile.multiplier)}
              </div>
              <div>
                {t('Production')}: {profile.successCount}/{profile.requestCount}
              </div>
              <div>
                {t('Judge Attempts')}: {profile.judgeSuccessCount ?? 0}/
                {profile.judgeAttemptCount ?? 0}
              </div>
              <div>
                {t('Full-pool Probes')}:{' '}
                {profile.fullPoolProbeSuccessCount ?? 0}/
                {profile.fullPoolProbeCount ?? 0}
              </div>
              <div>
                {t('Targeted Probes')}: {profile.targetedProbeSuccessCount ?? 0}
                /{profile.targetedProbeCount ?? 0}
              </div>
              <div>
                {t('Metric source')}: {profile.metricSource || t('n/a')} ·{' '}
                {profile.firstEventSampleCount ?? 0} first-event
              </div>
              <div>
                {t('p50 / p95')}:{' '}
                {profile.p50FirstModelEventLatencyMs ?? t('n/a')} /{' '}
                {profile.p95FirstModelEventLatencyMs ?? t('n/a')} ms
              </div>
              <div>
                {t('Profile Preference')}:{' '}
                {profile.profilePreferenceScore ?? t('n/a')} ·{' '}
                {profile.profilePreferenceMultiplier == null
                  ? t('n/a')
                  : (formatMultiplier(profile.profilePreferenceMultiplier) ??
                    t('n/a'))}
              </div>
              <div>
                {t('Contributions')}:{' '}
                {profile.costContribution?.toFixed(3) ?? t('n/a')} /{' '}
                {profile.speedContribution?.toFixed(3) ?? t('n/a')} /{' '}
                {profile.reliabilityContribution?.toFixed(3) ?? t('n/a')}
              </div>
              <div>
                {t('Eligibility')}: {profile.routingEligibility} ·{' '}
                {profile.blockingScope || t('none')}
              </div>
              <div>
                {t('Last error')}:{' '}
                {
                  monitorReason(profile.lastError || profile.statusReason, t)
                    .title
                }{' '}
                ·{' '}
                {
                  monitorReason(profile.lastError || profile.statusReason, t)
                    .code
                }
              </div>
              {profile.cooldownUntil && (
                <div>
                  {t('Cooldown')}:{' '}
                  {new Date(profile.cooldownUntil).toLocaleString()}
                </div>
              )}
            </>
          )}
          <div className='text-muted-foreground break-words'>
            {t('Latest Probe')}:{' '}
            {profile.latestProbe
              ? formatProbeResult(profile.latestProbe)
              : profile.probeStatus || t('never')}
            {profile.lastProbeAt &&
              ` · ${new Date(profile.lastProbeAt).toLocaleString()}`}
            {profile.probeLatencyMs != null &&
              ` · ${profile.probeLatencyMs} ms`}
          </div>
          {props.monitorProtocol && (
            <ProfileProbeTimeline
              id={id}
              protocol={props.monitorProtocol}
              range={props.probeRange ?? '48h'}
            />
          )}
        </div>
      )}
    </article>
  )
}

function ProfileProbeTimeline(props: {
  id: string
  protocol: Parameters<typeof getACUChannelMonitor>[4]
  range: ACUProbeTimelineRange
}) {
  const { t } = useTranslation()
  const timeline = useInfiniteQuery({
    queryKey: [
      'acu-profile-probe-timeline',
      props.id,
      props.protocol,
      props.range,
    ],
    queryFn: ({ pageParam, signal }) =>
      getACUChannelMonitor(
        '24h',
        'balanced',
        'standard',
        props.range,
        props.protocol,
        { view: 'timeline', profile: props.id, cursor: pageParam, signal }
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.data?.nextCursor,
    staleTime: 15_000,
  })
  const probes = timeline.data?.pages.flatMap(
    (page) => page.data?.probeHistory ?? []
  )
  const { bucketMs, bucketCount } = probeTimelineSpec(props.range)
  const buckets = probes
    ? buildProbeBuckets(
        probes,
        bucketMs,
        Math.floor(timeline.dataUpdatedAt / bucketMs) * bucketMs,
        bucketCount
      )
    : []
  return (
    <div className='grid gap-1'>
      {timeline.isPending && <span role='status'>{t('Loading')}</span>}
      {timeline.isError && (
        <Button
          variant='outline'
          onClick={() =>
            void (timeline.isFetchNextPageError
              ? timeline.fetchNextPage()
              : timeline.refetch())
          }
        >
          {t('Retry')}
        </Button>
      )}
      {probes && !timeline.hasNextPage && (
        <StatusTimeline
          label={`${t('Probe')} · ${props.range}`}
          buckets={buckets.map((bucket) => ({
            key: bucket.bucket,
            tone: classifyProbeBucket(bucket),
            title: probeBucketTitle(bucket),
          }))}
        />
      )}
      {probes?.map((probe) => (
        <div
          key={
            probe.probe_attempt_id ??
            `${probe.started_at}:${probe.execution_profile_id}`
          }
        >
          {new Date(probe.started_at).toLocaleString()} ·{' '}
          {formatProbeResult(probe)}
        </div>
      ))}
      {timeline.data?.pages[0]?.data?.probeHistory?.length === 0 && (
        <span>{t('No samples')}</span>
      )}
      {timeline.hasNextPage && (
        <Button
          variant='outline'
          disabled={timeline.isFetchingNextPage}
          onClick={() => void timeline.fetchNextPage()}
        >
          {t('Next page')}
        </Button>
      )}
    </div>
  )
}
