<script lang="ts">
  import { onDestroy, untrack } from 'svelte'
  import * as Go from '../../wailsjs/go/main/App'
  import type { params, project, venue } from '../../wailsjs/go/models'
  import { app } from './store.svelte'
  import { getPath, setPath } from './paths'
  import { clamp, decimals, fmt, fromPos, snap, toPos } from './format'
  import { paDirectivityDefaultFor } from './lineArray'
  import { isSubPhysical, isSubPhysicalOnlyPath, subAlignmentOf, subDefaultForPath, subSetupDefaultFor } from './subArray'
  import { createDebouncedLatest } from './subHeatmap'
  import {
    SUB_TIMING_DEBOUNCE_MS,
    buildSubTimingKey,
    formatAlignResultNotice,
    formatPairDiffWarning,
    guardedReasonLabel,
  } from './subTiming'
  import { isLineArrayDetailed, isLineArraySingleHorn } from './lineArray'
  import SubArrayEditor from './SubArrayEditor.svelte'

  // 音作りパネル。ListParams() の定義から自動生成する。パラメーターを足してもここは変えない。
  const GROUPS: Record<string, string> = {
    pa: 'PA質感',
    sub: 'サブウーファー',
    spatial: '空間',
    reverb: '残響',
    master: 'マスター',
  }

  // 選択肢の内部の値(JSONの値)と表示名が違うもの
  const OPTION_LABELS: Record<string, string> = {
    off: 'オフ',
    on: 'オン',
    classic: 'クラシック',
    physical: '物理モデル',
    foh: '自動 (FOH整合)',
    manual: '手動',
    synthetic: '合成 (synthetic)',
    'brown-duda': '球形頭部 (Brown–Duda)',
    kemar: '実測 (MIT KEMAR)',
    omni: '無指向',
    horn: 'ホーン',
    'line-array': 'ラインアレイ（簡易）',
    'line-array-detailed': 'ラインアレイ（詳細）',
    concrete: 'コンクリート',
    wood: '木材',
    curtain: '吸音幕',
    carpet: '吸音材・カーペット',
    membrane: '膜天井',
    outdoor: '野外(開放)',
  }

  let showAdvanced = $state(false)
  let collapsed = $state<Record<string, boolean>>({})
  let presetName = $state('')
  let selectedPreset = $state('')

  // サブ時間合わせの状態(物理モデルのときだけデバウンスして取得する)
  let timingData = $state<{ key: string; value: venue.SubTiming } | null>(null)
  let timingLoading = $state(false)
  let timingError = $state('')
  let aligning = $state(false)
  let alignNoticeState = $state.raw<{
    text: string
    isError: boolean
    proj: project.Project
    key: string
  } | null>(null)
  let alignSeq = 0

  const groups = $derived(
    Object.keys(GROUPS)
      .map((g) => ({
        id: g,
        specs: app.specs.filter((s) => s.group === g && (showAdvanced || !s.advanced)),
        all: app.specs.filter((s) => s.group === g),
      }))
      .filter((g) => g.all.length > 0),
  )

  const specPaths = $derived(new Set(app.specs.map((s) => s.path)))
  const subPhysical = $derived(isSubPhysical(app.proj?.sub))
  const subAlignment = $derived(subAlignmentOf(app.proj?.sub))

  const timingKey = $derived.by(() => {
    if (!app.proj || !subPhysical) return ''
    return buildSubTimingKey(app.proj)
  })

  type TimingReq = { key: string; proj: project.Project }

  const timingCtrl = createDebouncedLatest<TimingReq, venue.SubTiming>(
    SUB_TIMING_DEBOUNCE_MS,
    (req) => Go.SubTiming(req.proj),
    {
      onStart: () => {
        timingLoading = true
        timingError = ''
      },
      onResult: (value, req) => {
        if (!subPhysical || req.key !== timingKey) return
        timingLoading = false
        timingError = ''
        timingData = { key: req.key, value }
      },
      onError: (err, req) => {
        if (!subPhysical || req.key !== timingKey) return
        timingLoading = false
        timingData = null
        timingError = err instanceof Error ? err.message : String(err)
      },
    },
  )

  $effect(() => {
    if (!subPhysical || !timingKey) {
      timingCtrl.cancel()
      timingLoading = false
      timingError = ''
      timingData = null
      return
    }
    const p = untrack(() => app.proj)
    if (!p) return
    const cur = untrack(() => timingData)
    if (cur && cur.key === timingKey) {
      timingCtrl.cancel()
      timingError = ''
      timingLoading = false
      return
    }
    timingError = ''
    timingLoading = true
    const snapProj = untrack(() => $state.snapshot(p) as project.Project)
    timingCtrl.schedule({ key: timingKey, proj: snapProj })
  })

  onDestroy(() => {
    timingCtrl.cancel()
    alignSeq++
  })

  const currentTiming = $derived(subPhysical && timingData ? timingData.value : null)
  const timingStale = $derived(Boolean(timingData && timingData.key !== timingKey))
  const pairDiffWarning = $derived(
    subPhysical && currentTiming && !timingError && !timingStale
      ? formatPairDiffWarning(currentTiming, subAlignment)
      : null,
  )
  const alignNoticeVisible = $derived(
    Boolean(
      alignNoticeState &&
        app.proj === alignNoticeState.proj &&
        buildSubTimingKey(app.proj) === alignNoticeState.key,
    ),
  )
  const alignNotice = $derived(alignNoticeVisible && alignNoticeState ? alignNoticeState.text : '')
  const alignNoticeIsError = $derived(alignNoticeVisible && alignNoticeState ? alignNoticeState.isError : false)

  function clearAlignNotice() {
    alignNoticeState = null
  }

  function setAlignNotice(proj: project.Project, text: string, isError: boolean) {
    alignNoticeState = {
      text,
      isError,
      proj,
      key: buildSubTimingKey(proj),
    }
  }

  function bumpAlignSeq(): number {
    return ++alignSeq
  }

  function applyAlignedProject(res: { project: project.Project; timing: venue.SubTiming }, target: project.Project) {
    target.venue.subs = res.project.venue.subs.map((s) => ({ ...s }))
    target.sub = { ...res.project.sub }
    const nextKey = buildSubTimingKey(target)
    timingCtrl.cancel()
    timingLoading = false
    timingError = ''
    timingData = { key: nextKey, value: res.timing }
  }

  async function alignSubArray(prefix = '共通遅延を再計算しました', notifyGlobal = false) {
    const startProj = app.proj
    if (!startProj) return
    const mine = bumpAlignSeq()
    const startKey = buildSubTimingKey(startProj)
    const snapProj = $state.snapshot(startProj) as project.Project
    aligning = true
    clearAlignNotice()
    try {
      const res = await Go.AlignSubArray(snapProj)
      if (mine !== alignSeq || app.proj !== startProj || buildSubTimingKey(app.proj) !== startKey) return
      if (res.timing.guarded) {
        timingData = { key: startKey, value: res.timing }
        const msg = formatAlignResultNotice(res.timing, { prefix })
        setAlignNotice(startProj, msg, true)
        if (notifyGlobal) app.notify(msg)
        return
      }
      applyAlignedProject(res, startProj)
      const msg = formatAlignResultNotice(res.timing, { prefix })
      setAlignNotice(startProj, msg, false)
      if (notifyGlobal) app.notify(msg)
    } catch (err) {
      if (mine !== alignSeq || app.proj !== startProj || buildSubTimingKey(app.proj) !== startKey) return
      const msg = `共通遅延の計算に失敗しました: ${err instanceof Error ? err.message : String(err)}`
      setAlignNotice(startProj, msg, true)
      if (notifyGlobal) app.notify(msg)
    } finally {
      if (mine === alignSeq) aligning = false
    }
  }

  async function applyCardioidPreset(baseSubs: project.Speaker[], rearDelayMs: number) {
    const startProj = app.proj
    if (!startProj) return
    const mine = bumpAlignSeq()
    const startKey = buildSubTimingKey(startProj)
    const snapProj = $state.snapshot(startProj) as project.Project
    snapProj.venue.subs = baseSubs.map((s) => ({ ...s }))
    snapProj.sub.model = 'physical'
    snapProj.sub.alignment = 'manual'
    aligning = true
    clearAlignNotice()
    try {
      const res = await Go.AlignSubArray(snapProj)
      if (mine !== alignSeq || app.proj !== startProj || buildSubTimingKey(app.proj) !== startKey) return
      if (res.timing.guarded) {
        // ガード時は配置だけを共通遅延なしで反映し、理由を知らせる
        startProj.venue.subs = baseSubs.map((s) => ({ ...s }))
        startProj.sub = { ...startProj.sub, model: 'physical', alignment: 'manual' }
        const reason = guardedReasonLabel(res.timing.guarded)
        setAlignNotice(
          startProj,
          `カーディオイド配置を適用しました（共通遅延なし・前後差 ${rearDelayMs.toFixed(2)} ms・後列反転・手動）${reason ? ` — ${reason}` : ''}`,
          true,
        )
        return
      }
      applyAlignedProject(res, startProj)
      setAlignNotice(
        startProj,
        formatAlignResultNotice(res.timing, {
          prefix: 'カーディオイド配置を適用しました',
          rearDelayMs,
        }),
        false,
      )
    } catch (err) {
      if (mine !== alignSeq || app.proj !== startProj || buildSubTimingKey(app.proj) !== startKey) return
      startProj.venue.subs = baseSubs.map((s) => ({ ...s }))
      startProj.sub = { ...startProj.sub, model: 'physical', alignment: 'manual' }
      const detail = err instanceof Error ? err.message : String(err)
      setAlignNotice(
        startProj,
        `カーディオイド配置を適用しました（共通遅延の計算に失敗したため未補正: ${detail}）`,
        true,
      )
    } finally {
      if (mine === alignSeq) aligning = false
    }
  }

  function invalidateAlign() {
    bumpAlignSeq()
    aligning = false
  }

  function isDisabledSpec(spec: params.ParamSpec): boolean {
    return !subPhysical && isSubPhysicalOnlyPath(spec.path)
  }

  /** 既定値。残響とメインPAの種類・開き方は会場ごとに既定値が違うので、選択中の会場プリセットの値を使う。 */
  function defaultOf(spec: params.ParamSpec): number | string {
    const pr = app.venues.find((v) => v.id === app.proj?.venue.preset)
    // ↺ はメインPAの傾きを戻さないので、傾きが標準と違うときは今の配置に合う種類にする
    if (pr && spec.path === 'spatial.paDirectivity') {
      return paDirectivityDefaultFor(pr.pa.paDirectivity, pr.speakers, app.proj?.venue.speakers)
    }
    if (spec.path.startsWith('spatial.')) {
      const v = pr ? getPath(pr, spec.path.replace('spatial.', 'pa.')) : undefined
      if (typeof v === 'number' || typeof v === 'string') return v
    }
    // ↺ はサブの配置を戻さないので、会場ではなく今の並びに合う値にする
    if (spec.path === 'sub.model') return subSetupDefaultFor(app.proj?.venue.subs).model
    if (spec.path === 'sub.alignment') return subSetupDefaultFor(app.proj?.venue.subs).alignment
    if (spec.path.startsWith('reverb.')) {
      const v = pr ? getPath(pr, spec.path) : undefined
      if (typeof v === 'number' || (typeof v === 'string' && v !== '')) return v
    }
    return spec.kind === 'enum' ? spec.options[spec.default] : spec.default
  }

  function valueOf(spec: params.ParamSpec): number | string {
    const v = getPath(app.proj, spec.path)
    if (v === undefined || v === null || (spec.kind === 'enum' && v === '')) {
      return subDefaultForPath(spec.path) ?? defaultOf(spec)
    }
    return v
  }

  function changed(spec: params.ParamSpec): boolean {
    const v = valueOf(spec)
    const d = defaultOf(spec)
    return typeof v === 'number' && typeof d === 'number' ? Math.abs(v - d) > spec.step / 2 : v !== d
  }

  function set(spec: params.ParamSpec, v: number | string) {
    if (spec.path.startsWith('sub.') || spec.path === 'spatial.distanceRolloff') {
      invalidateAlign()
    }
    setPath(app.proj, spec.path, v)
  }

  function reset(spec: params.ParamSpec) {
    set(spec, defaultOf(spec))
  }

  function resetGroup(specs: params.ParamSpec[]) {
    for (const s of specs) reset(s)
  }

  function onNumber(spec: params.ParamSpec, text: string) {
    const x = parseFloat(text)
    if (Number.isFinite(x)) set(spec, snap(clamp(x, spec.min, spec.max), spec))
  }

  const selectedInfo = $derived(app.presets.find((p) => p.name === selectedPreset))

  async function choosePreset(name: string) {
    selectedPreset = name
    if (name) {
      invalidateAlign()
      await app.applyPreset(name)
    }
  }

  async function savePreset() {
    const name = presetName.trim()
    if (!name) return
    await app.savePreset(name)
    selectedPreset = name
    presetName = ''
  }

  async function deletePreset() {
    if (!selectedInfo || selectedInfo.readOnly) return
    await app.deletePreset(selectedInfo.name)
    selectedPreset = ''
  }

  function hasVisibleAlignmentSpec(groupSpecs: params.ParamSpec[]): boolean {
    return groupSpecs.some((s) => s.path === 'sub.alignment')
  }
</script>

<section class="panel">
  <div class="head">
    <h2>音作り</h2>
    <label class="adv"><input type="checkbox" bind:checked={showAdvanced} /> 詳細</label>
  </div>

  <div class="presets">
    <select value={selectedPreset} onchange={(e) => choosePreset(e.currentTarget.value)} aria-label="音作りプリセット">
      <option value="">プリセットを選択…</option>
      {#each app.presets as p (p.name)}
        <option value={p.name}>{p.readOnly ? '★ ' : ''}{p.name}</option>
      {/each}
    </select>
    <button class="danger icon" disabled={!selectedInfo || selectedInfo.readOnly} onclick={deletePreset} title="選択中のユーザープリセットを削除">削除</button>
    <input type="text" placeholder="名前を付けて保存" bind:value={presetName} onkeydown={(e) => e.key === 'Enter' && savePreset()} />
    <button disabled={!presetName.trim()} onclick={savePreset}>保存</button>
  </div>

  {#if app.proj}
    <div class="groups">
      {#each groups as g (g.id)}
        <div class="group">
          <div class="group-head">
            <button class="fold" onclick={() => (collapsed[g.id] = !collapsed[g.id])} aria-expanded={!collapsed[g.id]}>
              {collapsed[g.id] ? '▸' : '▾'} {GROUPS[g.id]}
            </button>
            <button class="icon reset" onclick={() => resetGroup(g.all)} title="このグループを既定値に戻す">↺</button>
          </div>
          {#if !collapsed[g.id]}
            {#each g.specs as spec (spec.path)}
              {@const v = valueOf(spec)}
              {@const disabled = isDisabledSpec(spec)}
              <div
                class="row"
                class:changed={changed(spec)}
                class:inactive={disabled}
                title={disabled ? '物理モデル選択時に有効です' : ''}
              >
                <!-- svelte-ignore a11y_no_static_element_interactions -->
                <span class="label" ondblclick={() => !disabled && reset(spec)} title={disabled ? `${spec.label}（物理モデル選択時に有効です）` : `${spec.label}(ダブルクリックで既定値に戻す)`}>
                  <i class="dot"></i>{spec.label}
                </span>
                {#if spec.kind === 'enum'}
                  <select value={v as string} {disabled} onchange={(e) => set(spec, e.currentTarget.value)}>
                    {#each spec.options as o (o)}<option value={o}>{OPTION_LABELS[o] ?? o}</option>{/each}
                  </select>
                {:else if spec.kind === 'int'}
                  <input
                    type="range"
                    min={spec.min}
                    max={spec.max}
                    step={spec.step}
                    {disabled}
                    value={v as number}
                    oninput={(e) => set(spec, Math.round(parseFloat(e.currentTarget.value)))}
                    aria-label={spec.label}
                  />
                  <input
                    type="number"
                    min={spec.min}
                    max={spec.max}
                    step={spec.step}
                    {disabled}
                    value={v as number}
                    onchange={(e) => onNumber(spec, e.currentTarget.value)}
                    style="width:6ch"
                  />
                  <span class="unit">{spec.unit}</span>
                {:else}
                  <input
                    type="range"
                    min="0"
                    max="1"
                    step="0.001"
                    {disabled}
                    value={toPos(v as number, spec)}
                    oninput={(e) => set(spec, fromPos(parseFloat(e.currentTarget.value), spec))}
                    aria-label={spec.label}
                  />
                  <input
                    type="number"
                    min={spec.min}
                    max={spec.max}
                    step={spec.step}
                    {disabled}
                    value={fmt(v as number, spec)}
                    onchange={(e) => onNumber(spec, e.currentTarget.value)}
                    style={`width:${Math.max(6, decimals(spec.step) + 5)}ch`}
                  />
                  <span class="unit">{spec.unit}</span>
                {/if}
              </div>
              {#if spec.path === 'spatial.paDirectivity' && isLineArrayDetailed(String(v))}
                <div class="pa-note">
                  各素子の距離・向き・位相差から直接音と初期反射の音色を計算します。到達時刻と方向はアレイ中央が基準です。{#if isLineArraySingleHorn(app.proj?.spatial)}1本のときはホーンと同じ音になります。{/if}
                </div>
              {/if}
              {#if spec.path === 'sub.alignment' && pairDiffWarning}
                <div class="sub-warn" role="status">
                  <span>{pairDiffWarning.text}</span>
                  {#if pairDiffWarning.showAlignButton}
                    <button
                      type="button"
                      class="align-btn"
                      disabled={aligning}
                      onclick={() => alignSubArray('前後差を保つ整合に切り替えました', true)}
                    >
                      {aligning ? '計算中…' : '前後差を保つ整合に切替'}
                    </button>
                  {/if}
                </div>
              {/if}
            {/each}
            {#if g.id === 'sub'}
              {#if !subPhysical && (specPaths.has('sub.reflectionMix') || specPaths.has('sub.modeMix') || specPaths.has('sub.alignment'))}
                <div class="sub-note">※ 反射・定在波・整合方式は「物理モデル」選択時に有効です。</div>
              {:else if subPhysical && subAlignment === 'manual' && specPaths.has('sub.alignment')}
                <div class="sub-note">手動モード: FOH自動遅延を行わず、各台設定をそのまま適用します。</div>
              {/if}
              {#if pairDiffWarning && !hasVisibleAlignmentSpec(g.specs)}
                <div class="sub-warn" role="status">
                  <span>{pairDiffWarning.text}</span>
                  {#if pairDiffWarning.showAlignButton}
                    <button
                      type="button"
                      class="align-btn"
                      disabled={aligning}
                      onclick={() => alignSubArray('前後差を保つ整合に切り替えました', true)}
                    >
                      {aligning ? '計算中…' : '前後差を保つ整合に切替'}
                    </button>
                  {/if}
                </div>
              {/if}
              <SubArrayEditor
                hasModelSpec={specPaths.has('sub.model')}
                hasAlignmentSpec={specPaths.has('sub.alignment')}
                modelHiddenByAdvanced={specPaths.has('sub.model') && !g.specs.some((s) => s.path === 'sub.model')}
                alignmentHiddenByAdvanced={specPaths.has('sub.alignment') && !g.specs.some((s) => s.path === 'sub.alignment')}
                timing={currentTiming}
                {timingLoading}
                {timingError}
                {timingStale}
                {aligning}
                externalNotice={alignNotice}
                externalNoticeIsError={alignNoticeIsError}
                onAlign={() => alignSubArray('共通遅延を再計算しました', false)}
                onApplyCardioid={applyCardioidPreset}
                onSubChange={invalidateAlign}
              />
            {/if}
          {/if}
        </div>
      {/each}
    </div>
  {/if}
</section>

<style>
  .panel { display: flex; flex-direction: column; min-height: 0; height: 100%; }
  .head { display: flex; align-items: center; justify-content: space-between; }
  .adv { color: var(--muted); display: flex; gap: 4px; align-items: center; }
  .presets { display: grid; grid-template-columns: 1fr auto; gap: 6px; margin-bottom: 10px; }
  .presets input[type='text'] { text-align: left; }
  .groups { overflow-y: auto; min-height: 0; flex: 1; padding-right: 4px; }
  .group { border-top: 1px solid var(--line); padding: 6px 0 8px; }
  .group-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 4px; }
  .fold { background: none; border: none; padding: 2px 0; font-weight: 600; }
  .reset { background: none; border-color: transparent; color: var(--muted); }
  .row { display: grid; grid-template-columns: 9.5em 1fr auto 3em; align-items: center; gap: 6px; padding: 2px 0; }
  .row > select { grid-column: 2 / 5; min-width: 0; width: 100%; }
  /* 長い名前は2行までに折り返す(はみ出す分は省略し、全文はツールチップで読める) */
  .label { color: var(--muted); position: relative; padding-left: 10px; cursor: default; line-height: 1.25; overflow: hidden; display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; word-break: break-all; }
  .changed .label { color: var(--text); }
  .inactive { opacity: 0.5; }
  .pa-note, .sub-note { font-size: 11px; color: var(--muted); line-height: 1.4; margin: 4px 0 2px; padding-left: 10px; }
  .sub-warn {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    margin: 5px 0 3px;
    padding: 6px 8px;
    border-radius: 4px;
    border: 1px solid color-mix(in srgb, var(--warn) 55%, var(--line));
    background: color-mix(in srgb, var(--warn) 10%, var(--bg));
    font-size: 11px;
    line-height: 1.4;
    color: var(--text);
  }
  .align-btn {
    padding: 2px 8px;
    font-size: 11px;
    border-color: var(--accent);
    background: var(--accent-dim);
    white-space: nowrap;
  }
  .dot { position: absolute; left: 0; top: 50%; width: 5px; height: 5px; margin-top: -2.5px; border-radius: 50%; background: transparent; }
  .changed .dot { background: var(--warn); }
  .unit { color: var(--muted); font-size: 11px; }
  .row input[type='number'] { padding: 2px 4px; appearance: textfield; }
  .row input[type='number']::-webkit-inner-spin-button { display: none; }
</style>
