import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

const categories = [
  [
    'semantic',
    'Preferences and facts',
    'No preferences or facts in this project.',
  ],
  [
    'procedural',
    'Methods and workflows',
    'No methods or workflows in this project.',
  ],
  ['episodic', 'Cases and process', 'No cases in this project.'],
] as const

type Kind = (typeof categories)[number][0]
type Entry = {
  id: string
  title: string
  text: string
  tags: string[]
  related: { kind: Kind; id: string }[]
  date?: string
  time?: string
  source?: string
  active?: boolean
  session_id?: string
  observation?: string
  action?: string
  reward?: string
  state?: string
}
type Wiki = {
  version: number
  available: boolean
  project: string
  projects: string[]
  counts: Record<Kind, number>
  items: Entry[]
  limit: number
  total: number
}

export type WikiAccountLookup = { user_id: string } | { username: string }

type AdminWiki = { user: { id: number; username: string }; memory: Wiki }

export function PreferenceWikiSwitch({ children }: { children: ReactNode }) {
  const { t } = useTranslation()
  const userId = useAuthStore((s) => s.auth.user?.id)
  const [modern, setModern] = useState(false)
  return (
    <section className='min-w-0 space-y-4' aria-label={t('My preferences')}>
      <header className='flex flex-wrap items-center justify-between gap-3'>
        <h2 className='text-lg font-semibold'>{t('My preferences')}</h2>
        <Button
          className='ml-auto'
          variant='outline'
          onClick={() => setModern((current) => !current)}
        >
          {modern
            ? t('Switch to the original view')
            : t('Switch to the new view')}
        </Button>
      </header>
      {modern ? <PreferenceWiki key={userId} userId={userId} /> : children}
    </section>
  )
}

export function PreferenceWiki(props: {
  userId?: number
  account?: WikiAccountLookup
}) {
  const { t } = useTranslation()
  const [project, setProject] = useState('')
  const [kind, setKind] = useState<Kind>('semantic')
  const [input, setInput] = useState('')
  const [search, setSearch] = useState('')
  const [offset, setOffset] = useState(0)
  const [selected, setSelected] = useState('')
  const [linked, setLinked] = useState('')
  const query = useQuery({
    queryKey: [
      'acu-preference-wiki',
      props.userId,
      props.account,
      project,
      kind,
      search,
      offset,
      linked,
    ],
    enabled: Boolean(props.userId),
    retry: false,
    placeholderData: props.account ? undefined : keepPreviousData,
    gcTime: 0,
    queryFn: async ({ signal }) => {
      const params = {
        project: project || undefined,
        kind,
        q: search || undefined,
        offset,
        entry: linked || undefined,
      }
      if (props.account) {
        const response = await api.get<{ success: boolean; data: AdminWiki }>(
          '/api/acu/private/admin/memory',
          {
            signal,
            skipErrorHandler: true,
            skipBusinessError: true,
            disableDuplicate: true,
            params: { ...params, ...props.account },
          }
        )
        const data = response.data.data
        if (
          !response.data.success ||
          data?.memory?.version !== 1 ||
          !data.user?.id
        ) {
          throw new Error('Invalid acu-mem response')
        }
        return data
      }
      const response = await api.get<{ success: boolean; data: Wiki }>(
        '/api/user/self/acu-preference-wiki',
        {
          signal,
          skipErrorHandler: true,
          disableDuplicate: true,
          params,
        }
      )
      const data = response.data.data
      if (!response.data.success || data?.version !== 1) {
        throw new Error('Invalid preference wiki response')
      }
      return { memory: data }
    },
  })
  const data = query.data?.memory
  const currentData = query.isPlaceholderData ? undefined : data
  const current =
    currentData?.items?.find((entry) => entry.id === selected) ??
    currentData?.items?.[0]
  const reset = () => {
    setOffset(0)
    setSelected('')
    setLinked('')
  }
  const activeCategory =
    categories.find(([value]) => value === kind) ?? categories[0]
  let articleContent: ReactNode
  if (query.isPending || query.isPlaceholderData) {
    articleContent = <p role='status'>{t('Loading preferences…')}</p>
  } else if (query.isError) {
    let message = t('Could not load this preference view.')
    if (props.account) {
      const response = isAxiosError<{ code?: string }>(query.error)
        ? query.error.response
        : undefined
      if (
        response?.status === 404 &&
        response.data?.code === 'ACU_MEM_ACCOUNT_NOT_FOUND'
      ) {
        message =
          'username' in props.account
            ? t(
                'No account matches that exact username. Check the spelling or search by user ID.'
              )
            : t('No account matches that user ID.')
      } else if (response?.status === 401 || response?.status === 403) {
        message = t('Root access is required to view memory records.')
      } else if (response?.status === 503) {
        message = t('Memory lookup is temporarily unavailable.')
      } else {
        message = t('Could not load this memory view.')
      }
    }

    articleContent = (
      <div role='alert' className='space-y-2'>
        <p>{message}</p>
        <Button variant='outline' onClick={() => void query.refetch()}>
          {t('Retry')}
        </Button>
      </div>
    )
  } else if (!data?.available) {
    articleContent = <p>{t('This account has no connected projects.')}</p>
  } else if (!current) {
    articleContent = (
      <p>{search ? t('No matching entries.') : t(activeCategory[2])}</p>
    )
  } else {
    articleContent = (
      <>
        <h3 className='text-xl font-semibold break-words'>
          {current.title || `#${current.id}`}
        </h3>
        {kind !== 'episodic' && (
          <p className='leading-7 break-words whitespace-pre-wrap'>
            {current.text}
          </p>
        )}
        <dl className='space-y-3 text-sm'>
          {(
            [
              [t('Observation'), current.observation],
              [t('Action'), current.action],
              [t('Case state'), current.state],
              [t('Outcome'), current.reward],
              [t('Source'), current.source],
              [t('Date'), current.date],
              [t('Recorded time'), current.time],
              [t('Session'), current.session_id],
              [t('Tags'), current.tags.join(' · ')],
              [
                t('Status'),
                current.active === false ? t('Inactive preference') : '',
              ],
            ] as const
          )
            .filter(([, value]) => value)
            .map(([label, value]) => (
              <div key={label}>
                <dt className='font-medium'>{label}</dt>
                <dd className='mt-1 break-words whitespace-pre-wrap'>
                  {value}
                </dd>
              </div>
            ))}
        </dl>
        {current.related.length > 0 && (
          <section className='space-y-2 border-t pt-3'>
            <h4 className='text-sm font-medium'>{t('Related entries')}</h4>
            <div className='flex flex-wrap gap-2'>
              {current.related.map((ref) => (
                <Button
                  key={`${ref.kind}-${ref.id}`}
                  variant='outline'
                  onClick={() => {
                    setProject(data.project)
                    setKind(ref.kind)
                    setOffset(0)
                    setInput('')
                    setSearch('')
                    setSelected('')
                    setLinked(ref.id)
                  }}
                >
                  {t(
                    categories.find(([value]) => value === ref.kind)?.[1] ??
                      activeCategory[1]
                  )}{' '}
                  #{ref.id}
                </Button>
              ))}
            </div>
          </section>
        )}
      </>
    )
  }
  return (
    <div className='min-w-0 space-y-4'>
      {props.account &&
        query.data &&
        !query.isError &&
        'user' in query.data && (
          <p role='status' className='text-sm font-medium break-words'>
            {query.data.user.username} (#{query.data.user.id})
          </p>
        )}
      <div className='flex flex-wrap items-end gap-3'>
        <label className='min-w-0 space-y-1 text-sm font-medium'>
          <span className='block'>{t('Project')}</span>
          <select
            className='bg-background border-input h-8 max-w-full rounded-lg border px-2'
            value={project || data?.project || ''}
            onChange={(event) => {
              setProject(event.target.value)
              setInput('')
              setSearch('')
              reset()
            }}
          >
            {(!data?.projects?.length || (!data.project && !project)) && (
              <option value=''>{t('Select a project')}</option>
            )}
            {data?.projects?.map((id) => (
              <option key={id} value={id}>
                {id}
              </option>
            ))}
          </select>
        </label>
        <form
          className='flex min-w-0 flex-1 flex-wrap items-end gap-2'
          onSubmit={(event) => {
            event.preventDefault()
            setSearch(input.trim())
            reset()
          }}
        >
          <label className='min-w-0 flex-1 space-y-1 text-sm font-medium'>
            <span className='block'>{t('Search this section')}</span>
            <Input
              type='search'
              maxLength={120}
              value={input}
              onChange={(event) => setInput(event.target.value)}
            />
          </label>
          <Button variant='outline' type='submit'>
            {t('Search')}
          </Button>
        </form>
      </div>
      <div className='grid min-w-0 gap-4 md:grid-cols-[minmax(10rem,1fr)_minmax(0,2.4fr)]'>
        <aside className='min-w-0 space-y-4'>
          <nav aria-label={t('Preference sections')} className='grid gap-2'>
            {categories.map(([value, label]) => (
              <Button
                key={value}
                className='justify-between'
                variant={kind === value ? 'default' : 'outline'}
                aria-pressed={kind === value}
                onClick={() => {
                  setKind(value)
                  setInput('')
                  setSearch('')
                  reset()
                }}
              >
                {t(label)}
                {data?.counts && <span>{data.counts[value]}</span>}
              </Button>
            ))}
          </nav>
          {Boolean(currentData?.items?.length) && (
            <nav aria-label={t('Section contents')} className='grid gap-1'>
              <h3 className='text-muted-foreground text-xs font-medium'>
                {t('Section contents')}
              </h3>
              {currentData?.items.map((entry) => (
                <Button
                  key={entry.id}
                  variant={current?.id === entry.id ? 'secondary' : 'ghost'}
                  className='h-auto justify-start px-2 py-2 text-left break-words whitespace-normal'
                  aria-current={current?.id === entry.id ? 'page' : undefined}
                  onClick={() => setSelected(entry.id)}
                >
                  {entry.title || `#${entry.id}`}
                </Button>
              ))}
            </nav>
          )}
          {currentData?.available &&
            (linked ||
              offset > 0 ||
              offset + currentData.limit < currentData.total) && (
              <div className='flex flex-wrap gap-2'>
                {linked ? (
                  <Button variant='outline' onClick={reset}>
                    {t('Back to section')}
                  </Button>
                ) : (
                  <>
                    <Button
                      variant='outline'
                      disabled={!offset}
                      onClick={() => {
                        setOffset(Math.max(0, offset - currentData.limit))
                        setSelected('')
                      }}
                    >
                      {t('Previous')}
                    </Button>
                    <Button
                      variant='outline'
                      disabled={offset + currentData.limit >= currentData.total}
                      onClick={() => {
                        setOffset(offset + currentData.limit)
                        setSelected('')
                      }}
                    >
                      {t('Next')}
                    </Button>
                  </>
                )}
              </div>
            )}
        </aside>
        <article className='bg-card min-w-0 space-y-4 rounded-xl border p-4 sm:p-6'>
          <p className='text-muted-foreground text-sm'>
            {t(activeCategory[1])}
          </p>
          {articleContent}
        </article>
      </div>
    </div>
  )
}
