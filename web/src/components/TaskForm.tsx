import { useState } from "react";
import type {
  Endpoint,
  MirrorOptions,
  MirrorTarget,
  Repo,
  Retention,
  Schedule,
  Task,
  TaskInput,
} from "../api";
import { ScheduleEditor } from "./ScheduleEditor";
import { btnCls, ErrorBox, Field, inputCls, primaryBtnCls } from "./ui";

const defaultRetention: Retention = {
  keepLatest: 10,
  keepDaily: 7,
  keepWeekly: 4,
  keepMonthly: 12,
};
const retentionFields: { key: keyof Retention; label: string }[] = [
  { key: "keepLatest", label: "保留最近 N 个" },
  { key: "keepDaily", label: "保留每日 N 个" },
  { key: "keepWeekly", label: "保留每周 N 个" },
  { key: "keepMonthly", label: "保留每月 N 个" },
];

const defaultMirror: MirrorOptions = {
  deleteMinFiles: 50,
  deleteRatio: 0.1,
  trashDays: 0,
};

export function TaskForm({
  initial,
  repos,
  endpoints,
  onSubmit,
  onCancel,
  error,
}: {
  initial?: Task;
  repos: Repo[];
  endpoints: Endpoint[];
  onSubmit: (t: TaskInput) => void;
  onCancel: () => void;
  error?: string | null;
}) {
  const [name, setName] = useState(initial?.name ?? "");
  const [mode, setMode] = useState<"backup" | "mirror">(
    initial?.mode ?? "backup",
  );
  const [remoteSrc, setRemoteSrc] = useState(
    (initial?.sourceEndpointId ?? "") !== "",
  );
  const [srcEndpoint, setSrcEndpoint] = useState(
    initial?.sourceEndpointId ?? "",
  );
  const [watch, setWatch] = useState(initial?.watch ?? false);
  const [mirrorTargets, setMirrorTargets] = useState<MirrorTarget[]>(
    initial?.mirrorTargets?.length
      ? initial.mirrorTargets
      : [{ endpointId: "", subPath: "" }],
  );
  const [minFiles, setMinFiles] = useState(
    initial?.mirror?.deleteMinFiles ?? defaultMirror.deleteMinFiles,
  );
  const [percent, setPercent] = useState(
    Math.round(
      (initial?.mirror?.deleteRatio ?? defaultMirror.deleteRatio) * 10000,
    ) / 100,
  );
  const [trashDays, setTrashDays] = useState(
    initial?.mirror?.trashDays ?? defaultMirror.trashDays,
  );
  const [sourcePath, setSourcePath] = useState(initial?.sourcePath ?? "");
  const [targets, setTargets] = useState<string[]>(
    initial?.targetRepoIds ?? [],
  );
  const [schedule, setSchedule] = useState<Schedule>(
    initial?.schedule ?? { kind: "manual" },
  );
  const [excludes, setExcludes] = useState(
    (initial?.excludes ?? []).join("\n"),
  );
  const [retain, setRetain] = useState(initial?.retention != null);
  const [retention, setRetention] = useState<Retention>(
    initial?.retention ?? defaultRetention,
  );
  const [enabled, setEnabled] = useState(initial?.enabled ?? true);

  function toggleTarget(id: string) {
    setTargets(
      targets.includes(id) ? targets.filter((t) => t !== id) : [...targets, id],
    );
  }

  function setMirrorTarget(i: number, patch: Partial<MirrorTarget>) {
    setMirrorTargets(
      mirrorTargets.map((t, j) => (j === i ? { ...t, ...patch } : t)),
    );
  }

  function submit(ev: React.FormEvent) {
    ev.preventDefault();
    const input: TaskInput = {
      name: name.trim(),
      mode,
      sourceEndpointId: remoteSrc ? srcEndpoint : "",
      sourcePath: sourcePath.trim(),
      watch: !remoteSrc && watch,
      schedule,
      excludes: excludes
        .split("\n")
        .map((l) => l.trim())
        .filter(Boolean),
      enabled,
    };
    if (mode === "mirror") {
      input.mirrorTargets = mirrorTargets.map((t) => ({
        endpointId: t.endpointId,
        subPath: t.subPath.trim(),
      }));
      input.mirror = {
        deleteMinFiles: minFiles,
        deleteRatio: percent / 100,
        trashDays,
      };
    } else {
      input.targetRepoIds = targets;
      input.retention = retain ? retention : null;
    }
    onSubmit(input);
  }

  return (
    <form
      onSubmit={submit}
      className="max-w-xl rounded border border-gray-200 bg-white p-4"
    >
      <ErrorBox message={error ?? null} />
      <Field label="名称" htmlFor="task-name">
        <input
          id="task-name"
          required
          className={inputCls}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </Field>
      <Field label="模式">
        <div className="flex gap-4 text-sm">
          <label className="flex items-center gap-1">
            <input
              type="radio"
              name="task-mode"
              checked={mode === "backup"}
              onChange={() => setMode("backup")}
            />
            备份
          </label>
          <label className="flex items-center gap-1">
            <input
              type="radio"
              name="task-mode"
              checked={mode === "mirror"}
              onChange={() => setMode("mirror")}
            />
            镜像
          </label>
        </div>
        {mode === "mirror" && (
          <p className="mt-1 text-xs text-gray-500">
            镜像会让目标与源保持一致，包括删除目标中多余的文件
          </p>
        )}
      </Field>
      <Field label="来源">
        <div className="flex gap-4 text-sm">
          <label className="flex items-center gap-1">
            <input
              type="radio"
              name="task-src-kind"
              checked={!remoteSrc}
              onChange={() => setRemoteSrc(false)}
            />
            本机路径
          </label>
          <label className="flex items-center gap-1">
            <input
              type="radio"
              name="task-src-kind"
              checked={remoteSrc}
              onChange={() => setRemoteSrc(true)}
            />
            端点
          </label>
        </div>
      </Field>
      {remoteSrc && (
        <Field label="来源端点" htmlFor="task-src-ep">
          <select
            id="task-src-ep"
            required
            className={inputCls}
            value={srcEndpoint}
            onChange={(e) => setSrcEndpoint(e.target.value)}
          >
            <option value="">请选择端点</option>
            {endpoints.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      <Field
        label="源路径"
        htmlFor="task-src"
        hint={
          remoteSrc ? "端点下的子路径，留空表示端点根" : "服务器上的绝对路径"
        }
      >
        <input
          id="task-src"
          required={!remoteSrc}
          className={inputCls}
          value={sourcePath}
          onChange={(e) => setSourcePath(e.target.value)}
        />
      </Field>
      {!remoteSrc && (
        <label className="mb-3 flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={watch}
            onChange={(e) => setWatch(e.target.checked)}
          />
          监听本机变化
        </label>
      )}
      {mode === "backup" ? (
        <Field label="目标仓库">
          {repos.length === 0 && (
            <p className="text-sm text-gray-500">
              暂无仓库，请先到「仓库」页创建
            </p>
          )}
          {repos.map((r) => (
            <label key={r.id} className="mb-1 flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={targets.includes(r.id)}
                onChange={() => toggleTarget(r.id)}
              />
              {r.name}
            </label>
          ))}
        </Field>
      ) : (
        <>
          <Field label="镜像目标">
            {mirrorTargets.map((t, i) => (
              <div key={i} className="mb-2 flex gap-2">
                <select
                  aria-label={`镜像目标端点 ${i + 1}`}
                  required
                  className={inputCls}
                  value={t.endpointId}
                  onChange={(e) =>
                    setMirrorTarget(i, { endpointId: e.target.value })
                  }
                >
                  <option value="">请选择端点</option>
                  {endpoints.map((e) => (
                    <option key={e.id} value={e.id}>
                      {e.name}
                    </option>
                  ))}
                </select>
                <input
                  aria-label={`镜像目标子路径 ${i + 1}`}
                  placeholder="子路径（可空）"
                  className={inputCls}
                  value={t.subPath}
                  onChange={(e) =>
                    setMirrorTarget(i, { subPath: e.target.value })
                  }
                />
                {mirrorTargets.length > 1 && (
                  <button
                    type="button"
                    className={btnCls}
                    onClick={() =>
                      setMirrorTargets(mirrorTargets.filter((_, j) => j !== i))
                    }
                  >
                    移除
                  </button>
                )}
              </div>
            ))}
            <button
              type="button"
              className={btnCls}
              onClick={() =>
                setMirrorTargets([
                  ...mirrorTargets,
                  { endpointId: "", subPath: "" },
                ])
              }
            >
              添加目标
            </button>
          </Field>
          <div className="mb-3">
            <div className="mb-1 text-sm font-medium text-gray-700">
              删除防护
            </div>
            <div className="grid grid-cols-2 gap-2">
              <Field label="至少 N 个文件" htmlFor="mirror-min">
                <input
                  id="mirror-min"
                  type="number"
                  min={1}
                  className={inputCls}
                  value={minFiles}
                  onChange={(e) => setMinFiles(Number(e.target.value))}
                />
              </Field>
              <Field label="且超过 X%" htmlFor="mirror-pct">
                <input
                  id="mirror-pct"
                  type="number"
                  min={0.1}
                  max={100}
                  step="any"
                  className={inputCls}
                  value={percent}
                  onChange={(e) => setPercent(Number(e.target.value))}
                />
              </Field>
            </div>
            <p className="text-xs text-gray-500">
              计划删除的文件数同时达到「至少 N 个」且超过目标现有文件的 X%
              时，任务暂停并等待确认（N 至少为 1，比例须大于 0；不改动则默认 50 个、10%）
            </p>
          </div>
          <Field
            label="回收站保留天数"
            htmlFor="mirror-trash"
            hint="0 = 关闭回收站；开启后被覆盖或删除的文件保留这么多天"
          >
            <input
              id="mirror-trash"
              type="number"
              min={0}
              max={3650}
              className={inputCls}
              value={trashDays}
              onChange={(e) => setTrashDays(Number(e.target.value))}
            />
          </Field>
        </>
      )}
      <Field label="调度">
        <ScheduleEditor value={schedule} onChange={setSchedule} />
      </Field>
      <Field label="排除规则" htmlFor="task-ex" hint="每行一条">
        <textarea
          id="task-ex"
          rows={4}
          className={inputCls + " font-mono"}
          value={excludes}
          onChange={(e) => setExcludes(e.target.value)}
        />
      </Field>
      {mode === "backup" && (
        <div className="mb-3">
          <label className="flex items-center gap-2 text-sm font-medium text-gray-700">
            <input
              type="checkbox"
              checked={retain}
              onChange={(e) => setRetain(e.target.checked)}
            />
            启用保留策略
          </label>
          {!retain && (
            <p className="mt-1 text-xs text-gray-500">
              未启用时永久保留所有快照
            </p>
          )}
          {retain && (
            <div className="mt-2 grid grid-cols-2 gap-2">
              {retentionFields.map((f) => (
                <Field key={f.key} label={f.label} htmlFor={`ret-${f.key}`}>
                  <input
                    id={`ret-${f.key}`}
                    type="number"
                    min={0}
                    className={inputCls}
                    value={retention[f.key]}
                    onChange={(e) =>
                      setRetention({
                        ...retention,
                        [f.key]: Number(e.target.value),
                      })
                    }
                  />
                </Field>
              ))}
            </div>
          )}
        </div>
      )}
      <label className="mb-4 flex items-center gap-2 text-sm">
        <input
          type="checkbox"
          checked={enabled}
          onChange={(e) => setEnabled(e.target.checked)}
        />
        启用任务
      </label>
      <div className="flex gap-2">
        <button type="submit" className={primaryBtnCls}>
          保存
        </button>
        <button type="button" className={btnCls} onClick={onCancel}>
          取消
        </button>
      </div>
    </form>
  );
}
