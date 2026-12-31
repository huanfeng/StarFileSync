import { useQueryClient } from '@tanstack/react-query'
import { Check } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { toast } from 'sonner'
import { Button, Card, cn, TopBar } from '@star/ui'
import { api, ApiError } from '../../api'
import { qk, useEndpoints, useRepos } from '../../lib/queries'
import { ModeStep } from './sections/ModeStep'
import { RepoSection } from './sections/RepoSection'
import { ScheduleSection } from './sections/ScheduleSection'
import { SourceSection } from './sections/SourceSection'
import { SummaryStep } from './sections/SummaryStep'
import { TargetSection } from './sections/TargetSection'
import {
  buildTaskInput,
  defaultTaskName,
  initialWizardState,
  isAdvancedValid,
  isMirrorTargetsValid,
  isRepoChoiceReady,
  isScheduleValid,
  isSourceValid,
  multiSources,
  repoChoiceFromLocate,
  repoMode,
  type RepoChoice,
  type WizardState,
} from './wizardModel'

const steps = [
  { title: '任务类型', desc: '需要找回旧版本选备份，需要直接查看文件选镜像' },
  { title: '源', desc: '指定要备份或镜像的源目录' },
  { title: '目标', desc: '' },
  { title: '运行计划', desc: '设置自动运行方式；任务创建后仍可手动运行' },
  { title: '确认', desc: '核对任务配置；高级选项可展开调整' },
]

const alreadyExistsMessage = '该位置已有备份库，请改为连接'
const registeredMessage = '该位置已登记备份库，已改为复用'

function errMsg(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

/** 建库时后端返回 409：位置已登记，或位置上已有 kopia 库 */
function isConflict(e: unknown): boolean {
  return e instanceof ApiError && e.status === 409
}

function repoText(c: RepoChoice, reuseName?: string): string {
  switch (repoMode(c)) {
    case null:
      return c.kind === 'reuse' ? `复用已登记的备份库${reuseName ? `「${reuseName}」` : ''}` : '（未选择）'
    case 'connect':
      return '连接位置上已有的备份库'
    case 'create':
      return '新建备份库'
  }
}

/** 新建任务向导：任务类型 → 源 → 目标 → 运行计划 → 确认 */
export function TaskWizard() {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const endpoints = useEndpoints()
  const repos = useRepos()
  const [s, setS] = useState<WizardState>(initialWizardState)
  const [remote, setRemote] = useState(false)
  const [step, setStep] = useState(1)
  const [nameEdited, setNameEdited] = useState(false)
  const [runNow, setRunNow] = useState(false)
  const [repoError, setRepoError] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)
  // 备份库检测：位置 + 「重新检测」次数构成检测键；结果带键，键变了即视为检测中
  const [recheck, setRecheck] = useState(0)
  const [located, setLocated] = useState<{ key: string; error?: string } | null>(null)

  const patch = (p: Partial<WizardState>) => setS((prev) => ({ ...prev, ...p }))

  const target = s.backupTarget
  const subPath = target.subPath.trim()
  const locateKey = s.mode === 'backup' && target.endpointId ? `${target.endpointId}\n${subPath}\n${recheck}` : null
  const locating = locateKey !== null && located?.key !== locateKey

  // 到了第 3 步才检测；换位置或点「重新检测」时重新检测。
  // 前后翻步、切换模式不改变检测键，已填的密码不会被重置。
  useEffect(() => {
    if (step < 3 || !locateKey || located?.key === locateKey) return
    let alive = true
    const endpointId = target.endpointId
    const timer = setTimeout(() => {
      api.locateRepo(endpointId, subPath).then(
        (r) => {
          if (!alive) return
          setLocated({ key: locateKey, error: r.error })
          patch({ repo: repoChoiceFromLocate(r) })
          setRepoError(null)
        },
        (e: unknown) => {
          if (!alive) return
          setLocated({ key: locateKey, error: errMsg(e) })
          patch({ repo: repoChoiceFromLocate({ registered: null, exists: false, error: errMsg(e) }) })
          setRepoError(null)
        },
      )
    }, 300)
    return () => {
      alive = false
      clearTimeout(timer)
    }
  }, [step, locateKey, located?.key, target.endpointId, subPath])

  const endpointList = endpoints.data ?? []
  const reuseName = s.repo.kind === 'reuse' ? repos.data?.find((r) => r.id === (s.repo as { repoId: string }).repoId)?.name : undefined

  function stepValid(n: number): boolean {
    switch (n) {
      case 1:
        return true
      case 2:
        return isSourceValid(s, remote)
      case 3:
        return s.mode === 'mirror'
          ? isMirrorTargetsValid(s)
          : target.endpointId !== '' && !locating && isRepoChoiceReady(s.repo)
      case 4:
        return isScheduleValid(s.schedule)
      default:
        return s.name.trim() !== '' && isAdvancedValid(s)
    }
  }
  const reachable = (n: number) => n <= step || Array.from({ length: n - 1 }, (_, i) => i + 1).every(stepValid)

  function goto(n: number) {
    // 进入确认页时，用户没改过名称就按当前选择生成默认名
    if (n === 5 && !nameEdited) patch({ name: defaultTaskName(s, endpointList) })
    setError(null)
    setStep(n)
  }

  async function submit() {
    setSubmitting(true)
    setError(null)
    setRepoError(null)
    try {
      let repoId: string | null = null
      if (s.mode === 'backup') {
        const c = s.repo
        const mode = repoMode(c)
        if (c.kind === 'reuse') {
          repoId = c.repoId
        } else if (mode !== null) {
          try {
            const r = await api.createRepo({
              name: `${s.name.trim()} 备份库`,
              endpointId: target.endpointId,
              subPath,
              password: c.password,
              mode,
            })
            repoId = r.id
            // 库已建好；若随后建任务失败，重试时直接复用，不再重复建库
            patch({ repo: { kind: 'reuse', repoId: r.id } })
            void qc.invalidateQueries({ queryKey: qk.repos })
          } catch (e) {
            if (isConflict(e)) {
              // 409：重新检测一次，按真实状态改选「复用」或「连接」
              const loc = await api.locateRepo(target.endpointId, subPath).catch(() => null)
              if (loc?.registered) {
                patch({ repo: { kind: 'reuse', repoId: loc.registered } })
                void qc.invalidateQueries({ queryKey: qk.repos })
                setRepoError(registeredMessage)
              } else if (mode === 'create') {
                patch({ repo: { kind: 'connect', password: c.password } })
                setRepoError(alreadyExistsMessage)
              } else {
                setRepoError(errMsg(e))
              }
            } else {
              setRepoError(errMsg(e))
            }
            setStep(3)
            return
          }
        }
      }

      let created
      try {
        created = await api.createTask(buildTaskInput(s, repoId))
      } catch (e) {
        setError(errMsg(e))
        return
      }
      void qc.invalidateQueries({ queryKey: qk.tasks })
      void qc.invalidateQueries({ queryKey: qk.status })
      if (runNow) {
        try {
          await api.runTask(created.id)
        } catch (e) {
          toast.error(`任务已创建，但启动运行失败：${errMsg(e)}`)
        }
      }
      toast.success(`已创建任务「${created.name}」`)
      navigate('/')
    } finally {
      setSubmitting(false)
    }
  }

  const current = steps[step - 1]
  const desc =
    step === 3 ? (s.mode === 'mirror' ? '选择镜像目标所在的存储位置' : '选择备份库所在的存储位置') : current.desc

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-4">
      <TopBar title="新建任务" />

      <ol aria-label="步骤" className="flex flex-wrap gap-1">
        {steps.map((st, i) => {
          const n = i + 1
          const done = n < step
          return (
            <li key={st.title}>
              <button
                type="button"
                aria-current={n === step ? 'step' : undefined}
                disabled={!reachable(n) || submitting}
                onClick={() => goto(n)}
                className={cn(
                  'flex items-center gap-2 rounded-xl px-3 py-1.5 text-sm transition-colors disabled:opacity-50',
                  n === step ? 'bg-accent-soft font-medium text-accent' : 'text-muted hover:bg-surface-hover hover:text-text',
                )}
              >
                <span
                  className={cn(
                    'inline-flex size-5 items-center justify-center rounded-full border text-xs',
                    n === step ? 'border-accent' : 'border-border',
                  )}
                >
                  {done ? <Check className="size-3" /> : n}
                </span>
                {st.title}
              </button>
            </li>
          )
        })}
      </ol>

      <Card className="flex flex-col gap-5 p-5">
        <div>
          <h2 className="text-base font-semibold">{current.title}</h2>
          {desc && <p className="mt-0.5 text-xs text-muted">{desc}</p>}
        </div>

        {step === 1 && <ModeStep value={s.mode} onChange={(mode) => patch({ mode })} />}
        {step === 2 && (
          <SourceSection
          source={s.source}
          onChange={(source) => patch({ source })}
          remote={remote}
          onRemoteChange={setRemote}
          paths={s.sourcePaths}
          onPathsChange={s.mode === 'backup' ? (sourcePaths) => patch({ sourcePaths }) : undefined}
        />
        )}
        {step === 3 && (
          <TargetSection
            state={s}
            onChange={patch}
            repo={
              <RepoSection
                choice={s.repo}
                onChange={(repo) => {
                  patch({ repo })
                  setRepoError(null)
                }}
                locating={locating}
                noTarget={!target.endpointId}
                locateError={located?.key === locateKey ? located?.error : undefined}
                reuseName={reuseName}
                error={repoError}
                onRecheck={() => setRecheck((n) => n + 1)}
              />
            }
          />
        )}
        {step === 4 && (
          <ScheduleSection
            schedule={s.schedule}
            onScheduleChange={(schedule) => patch({ schedule })}
            watch={s.watch}
            onWatchChange={(watch) => patch({ watch })}
            localSource={!remote}
          multiSource={multiSources(s) !== null}
          />
        )}
        {step === 5 && (
          <SummaryStep
            state={s}
            onChange={(p) => {
              if ('name' in p) setNameEdited(true)
              patch(p)
            }}
            endpoints={endpointList}
            repoText={repoText(s.repo, reuseName)}
            runNow={runNow}
            onRunNowChange={setRunNow}
          />
        )}

        {error && (
          <p role="alert" className="rounded-xl bg-danger-soft px-3 py-2 text-sm text-danger">
            {error}
          </p>
        )}

        <div className="flex items-center gap-2 border-t border-border pt-4">
          <Button disabled={submitting} onClick={() => navigate('/tasks')}>
            取消
          </Button>
          <div className="ml-auto flex gap-2">
            {step > 1 && (
              <Button disabled={submitting} onClick={() => goto(step - 1)}>
                上一步
              </Button>
            )}
            {step < 5 ? (
              <Button variant="primary" disabled={!stepValid(step)} onClick={() => goto(step + 1)}>
                下一步
              </Button>
            ) : (
              <Button variant="primary" loading={submitting} disabled={![1, 2, 3, 4, 5].every(stepValid)} onClick={submit}>
                创建
              </Button>
            )}
          </div>
        </div>
      </Card>
    </div>
  )
}
