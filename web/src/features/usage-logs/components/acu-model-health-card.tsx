import { ChevronDown, ChevronRight } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { publicChannelAlias } from '@/features/acu/lib/public-channel-alias'
import { cn } from '@/lib/utils'

import type { ACUProbeTimelineRange } from '../api'
import {
  classifyHistoryBucket,
  classifyModelProbeBucket,
  probeBucketTitle,
  type ACUModelOverview,
} from './acu-channel-health-model'
import { StatusTimeline } from './acu-health-timeline'
import { ACUModelPriceRange } from './acu-model-price-range'
import {
  ACUMonitorProfile,
  type ACUMonitorProfileActions,
} from './acu-monitor-profile'
import { mergeProbeBars, type ProbeBarCell } from './acu-probe-bar-model'
import { ACUProbeBar } from './acu-probe-bars'

export function ACUModelHealthCard(
  props: ACUMonitorProfileActions & {
    model: ACUModelOverview
    focusedLine?: string
    showDiagnostics?: boolean
    probeRange?: ACUProbeTimelineRange
    probeBars?: ReadonlyMap<string, ProbeBarCell[]>
    monitorProtocol?: Parameters<
      typeof import('../api').getACUChannelMonitor
    >[4]
  }
) {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState(() =>
    Boolean(
      props.focusedLine &&
      props.model.profiles.some(
        (profile) =>
          publicChannelAlias(profile.provider, profile.channel) ===
          props.focusedLine
      )
    )
  )
  const profiles = props.focusedLine
    ? props.model.profiles.filter(
        (profile) =>
          publicChannelAlias(profile.provider, profile.channel) ===
          props.focusedLine
      )
    : props.model.profiles
  const token = props.tokenProfileActions
  const priceRangeScope = props.priceRangeActions?.scope ?? token?.scope
  const applyPriceRange = props.priceRangeActions?.onApply ?? token?.onApply
  return (
    <section
      className={cn(
        'bg-background min-w-0 self-start overflow-hidden rounded-lg border',
        expanded && 'xl:col-span-2'
      )}
    >
      <button
        type='button'
        className='flex w-full min-w-0 items-center gap-2 p-3 text-left sm:p-4'
        aria-expanded={expanded}
        onClick={() => setExpanded((current) => !current)}
      >
        {expanded ? (
          <ChevronDown className='size-4 shrink-0' />
        ) : (
          <ChevronRight className='size-4 shrink-0' />
        )}
        <h3 className='min-w-0 text-sm font-semibold break-all'>
          {props.model.modelId}
        </h3>
        <Badge variant='outline'>
          {props.model.eligibleCount}/{props.model.totalCount}{' '}
          {t('available lines')}
        </Badge>
      </button>
      <div className='bg-muted/10 space-y-2 border-t p-3 sm:px-4'>
        {props.showDiagnostics && (
          <StatusTimeline
            label={t('Production')}
            buckets={props.model.buckets.map((bucket) => ({
              key: bucket.bucket,
              tone: classifyHistoryBucket(bucket),
              title: `${new Date(bucket.bucket).toLocaleString()} · ${bucket.success_count}/${bucket.request_count}`,
            }))}
          />
        )}
        {props.probeBars ? (
          <ACUProbeBar
            anySuccess
            range={props.probeRange ?? '48h'}
            cells={mergeProbeBars(
              profiles.map((profile) => profile.executionProfileId),
              props.probeBars
            )}
          />
        ) : null}
        {!props.probeBars &&
          (!props.monitorProtocol ||
            props.model.probeBuckets.some(
              (bucket) => bucket.totalCount > 0
            )) && (
            <StatusTimeline
              label={`${t('Probe')} · ${props.probeRange ?? '48h'}`}
              buckets={props.model.probeBuckets.map((bucket) => ({
                key: bucket.bucket,
                tone: classifyModelProbeBucket(bucket),
                title: probeBucketTitle(bucket),
              }))}
            />
          )}
        {props.showDiagnostics && (
          <div className='text-muted-foreground text-xs'>
            {props.model.availability === null
              ? t('No production traffic')
              : `${props.model.successCount}/${props.model.requestCount} · ${(props.model.availability * 100).toFixed(2)}%`}
          </div>
        )}
      </div>
      {expanded && (
        <>
          {(token || props.priceRangeActions) && (
            <div className='bg-muted/20 border-t px-3 py-3 sm:px-4'>
              {token && !props.priceRangeActions && (
                <div className='mb-2 text-xs font-medium break-words'>
                  {t('This API key')}: {token.tokenName}
                </div>
              )}
              {props.showDiagnostics && priceRangeScope && applyPriceRange && (
                <ACUModelPriceRange
                  key={`${props.priceRangeActions?.targetLabel ?? token?.scope?.tokenId ?? 'key'}:${props.model.modelId}`}
                  modelId={props.model.modelId}
                  profiles={profiles}
                  scope={priceRangeScope}
                  isAdmin={props.showDiagnostics ?? false}
                  pending={profiles.some(
                    (profile) =>
                      props.priceRangeActions?.pending ??
                      token?.isPending(profile.executionProfileId) ??
                      false
                  )}
                  targetLabel={
                    props.priceRangeActions?.targetLabel ?? t('This API key')
                  }
                  onApply={applyPriceRange}
                />
              )}
            </div>
          )}
          <div className='border-t'>
            {profiles.map((profile) => (
              <ACUMonitorProfile
                {...props}
                key={`${token?.scope?.tokenId ?? ''}:${profile.executionProfileId}`}
                profile={profile}
                probeBarCells={
                  props.probeBars?.get(profile.executionProfileId) ??
                  props.probeBars?.get('')
                }
              />
            ))}
          </div>
        </>
      )}
    </section>
  )
}
