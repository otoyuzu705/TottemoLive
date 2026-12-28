<script lang="ts">
  import { project, type venue } from '../../wailsjs/go/models'
  import { app } from './store.svelte'
  import {
    MAX_SUBS,
    SUB_DELAY_MAX,
    SUB_DELAY_MIN,
    SUB_GAIN_MAX,
    SUB_GAIN_MIN,
    SUB_PRESET_LABELS,
    buildSubPreset,
    canAddSub,
    clampSubCoordX,
    clampSubCoordY,
    clampSubCoordZ,
    clampSubDelay,
    clampSubGain,
    createAddedSub,
    isSubPhysical,
    subAlignmentOf,
    subDelayOf,
    subGainOf,
    subModelOf,
    subPolarityOf,
    type SubAlignment,
    type SubModel,
    type SubPresetId,
    type SubSpeakerState,
  } from './subArray'
  import {
    formatCappedNotice,
    formatCurrentCancelledNotice,
    formatDeg1,
    formatDropDb,
    formatMs2,
    formatPhaseDriftNotice,
    guardedReasonLabel,
  } from './subTiming'

  let {
    hasModelSpec = false,
    hasAlignmentSpec = false,
    modelHiddenByAdvanced = false,
    alignmentHiddenByAdvanced = false,
    timing = null,
    timingLoading = false,
    timingError = '',
    timingStale = false,
    aligning = false,
    externalNotice = '',
    externalNoticeIsError = false,
    onAlign = () => {},
    onApplyCardioid = () => {},
    onSubChange = () => {},
  }: {
    hasModelSpec?: boolean
    hasAlignmentSpec?: boolean
    modelHiddenByAdvanced?: boolean
    alignmentHiddenByAdvanced?: boolean
    timing?: venue.SubTiming | null
    timingLoading?: boolean
    timingError?: string
    timingStale?: boolean
    aligning?: boolean
    externalNotice?: string
    externalNoticeIsError?: boolean
    onAlign?: () => void
    onApplyCardioid?: (subs: project.Speaker[], rearDelayMs: number) => void
    onSubChange?: () => void
  } = $props()

  let open = $state(false)
  let localNoticeState = $state.raw<{ text: string; proj: project.Project } | null>(null)
  let useExternalNotice = $state(false)

  const localNotice = $derived(
    localNoticeState && app.proj === localNoticeState.proj ? localNoticeState.text : '',
  )
  const displayNotice = $derived(useExternalNotice ? externalNotice : localNotice)
  const displayNoticeIsError = $derived(useExternalNotice ? externalNoticeIsError : false)

  const preset = $derived(app.venues.find((v) => v.id === app.proj?.venue.preset))
  const widthM = $derived(preset?.widthM ?? 20)
  const depthM = $derived(preset?.depthM ?? 20)
  const ceilM = $derived(app.proj && app.proj.reverb.ceilingHeightM > 0 ? app.proj.reverb.ceilingHeightM : 20)
  const subs = $derived(app.proj?.venue.subs ?? [])
  const model = $derived(subModelOf(app.proj?.sub))
  const isPhysical = $derived(isSubPhysical(app.proj?.sub))
  const alignment = $derived(subAlignmentOf(app.proj?.sub))
  const subOff = $derived(app.proj?.sub.enabled !== 'on')

  const phaseUnavailable = $derived(
    Boolean(
      timing &&
        (timing.currentCancelled ||
          timing.guarded === 'no-mains' ||
          timing.guarded === 'no-subs'),
    ),
  )
  const guardedNotice = $derived(!timingStale && timing ? guardedReasonLabel(timing.guarded) : '')
  const currentCancelledNotice = $derived(!timingStale ? formatCurrentCancelledNotice(timing) : '')
  const cappedNotice = $derived(!timingStale ? formatCappedNotice(timing) : '')
  const driftNotice = $derived(!timingStale ? formatPhaseDriftNotice(timing, alignment) : '')

  function setModel(next: SubModel) {
    if (!app.proj) return
    onSubChange()
    app.proj.sub.model = next
  }

  function setAlignment(next: SubAlignment) {
    if (!app.proj) return
    onSubChange()
    app.proj.sub.alignment = next
  }

  function toProjectSpeaker(s: SubSpeakerState): project.Speaker {
    const inst = project.Speaker.createFrom({
      aimYawDeg: s.aimYawDeg ?? 0,
      aimTiltDeg: s.aimTiltDeg ?? 0,
      subDelayMs: subDelayOf(s),
      subPolarity: subPolarityOf(s),
      subGainDb: subGainOf(s),
      id: s.id,
      x: s.x,
      y: s.y,
      z: s.z,
    })
    // Wails再生成後の project.Speaker 型を満たしつつ、Svelte 5 の深いリアクティビティを保つためプレーンオブジェクト化
    return { ...inst }
  }

  function applyPreset(id: SubPresetId) {
    const proj = app.proj
    if (!proj) return
    const result = buildSubPreset(id, widthM, depthM)
    if (id === 'cardioid') {
      useExternalNotice = true
      localNoticeState = null
      onApplyCardioid(result.subs.map(toProjectSpeaker), result.rearDelayMs ?? 0)
      return
    }
    onSubChange()
    proj.venue.subs = result.subs.map(toProjectSpeaker)
    proj.sub.alignment = result.alignment
    const label = SUB_PRESET_LABELS.find((p) => p.id === id)?.label ?? id
    useExternalNotice = false
    localNoticeState = { text: `${label}配置を適用しました（${result.subs.length}台・自動FOH整合）`, proj }
  }

  function handleAlignClick() {
    useExternalNotice = true
    localNoticeState = null
    onAlign()
  }

  function addSub() {
    if (!app.proj || !canAddSub(app.proj.venue.subs)) return
    onSubChange()
    app.proj.venue.subs = [...app.proj.venue.subs, toProjectSpeaker(createAddedSub(app.proj.venue.subs, widthM))]
    useExternalNotice = false
    localNoticeState = null
  }

  function removeSub(index: number) {
    if (!app.proj) return
    onSubChange()
    app.proj.venue.subs = app.proj.venue.subs.filter((_, i) => i !== index)
    useExternalNotice = false
    localNoticeState = null
  }

  function updateCoord(s: SubSpeakerState, field: 'x' | 'y' | 'z', text: string) {
    const n = parseFloat(text)
    if (!Number.isFinite(n)) return
    onSubChange()
    if (field === 'x') s.x = clampSubCoordX(n, widthM)
    else if (field === 'y') s.y = clampSubCoordY(n, depthM)
    else s.z = clampSubCoordZ(n, ceilM)
  }

  function updateGain(s: SubSpeakerState, text: string) {
    const n = parseFloat(text)
    if (!Number.isFinite(n)) return
    onSubChange()
    s.subGainDb = clampSubGain(n)
  }

  function updateDelay(s: SubSpeakerState, text: string) {
    const n = parseFloat(text)
    if (!Number.isFinite(n)) return
    onSubChange()
    s.subDelayMs = clampSubDelay(n)
  }

  function togglePolarity(s: SubSpeakerState) {
    if (!isPhysical) return
    onSubChange()
    s.subPolarity = subPolarityOf(s) === 'inverted' ? 'normal' : 'inverted'
  }
</script>

{#if app.proj}
  <div class="sub-editor">
    <button
      type="button"
      class="sub-fold"
      aria-expanded={open}
      onclick={() => (open = !open)}
    >
      <span>{open ? '▾' : '▸'} サブ配置・配列編集</span>
      <span class="badges">
        {#if subOff}<span class="badge muted">オフ中</span>{/if}
        <span class="badge">{subs.length}/{MAX_SUBS}台</span>
      </span>
    </button>

    {#if open}
      <div class="sub-body">
        {#if !hasModelSpec || !hasAlignmentSpec}
          <div class="mode-controls">
            {#if !hasModelSpec}
              <div class="mode-row">
                <span class="mode-label">モデル</span>
                <div class="seg" role="group" aria-label="サブウーファー物理モデル">
                  <button type="button" class:active={model === 'classic'} aria-pressed={model === 'classic'} onclick={() => setModel('classic')}>クラシック</button>
                  <button type="button" class:active={model === 'physical'} aria-pressed={model === 'physical'} onclick={() => setModel('physical')}>物理モデル</button>
                </div>
              </div>
            {/if}
            {#if !hasAlignmentSpec}
              <div class="mode-row" class:dim={!isPhysical} title={isPhysical ? '' : '物理モデル選択時に有効です'}>
                <span class="mode-label">整合</span>
                <div class="seg" role="group" aria-label="サブアライメント">
                  <button type="button" disabled={!isPhysical} class:active={alignment === 'foh'} aria-pressed={alignment === 'foh'} onclick={() => setAlignment('foh')}>自動 (FOH)</button>
                  <button type="button" disabled={!isPhysical} class:active={alignment === 'manual'} aria-pressed={alignment === 'manual'} onclick={() => setAlignment('manual')}>手動</button>
                </div>
              </div>
            {/if}
          </div>
        {:else if modelHiddenByAdvanced || alignmentHiddenByAdvanced}
          <p class="hint">
            モデル・整合の切替は右上の「詳細」をオンにすると表示されます。
          </p>
        {/if}

        {#if !isPhysical}
          <div class="classic-banner">
            <span>クラシックモデルでは、各台のレベル・極性・遅延は無効です。</span>
            <button type="button" class="switch-btn" onclick={() => setModel('physical')}>物理モデルに切替</button>
          </div>
        {:else}
          <p class="hint">
            {#if alignment === 'manual'}
              手動モード: FOH自動遅延なし。各台の遅延・極性・レベルをそのまま適用します。
            {:else}
              自動(FOH)モード: 客席中央(FOH基準点)を基準にメインPAと時間整合します。
            {/if}
          </p>
        {/if}

        <div class="preset-block">
          <div class="sub-label">配置プリセット（会場 {widthM}×{depthM} m に最適化）</div>
          <div class="preset-grid">
            {#each SUB_PRESET_LABELS as p (p.id)}
              <button
                type="button"
                class="preset-btn"
                title={p.hint}
                disabled={aligning && p.id === 'cardioid'}
                onclick={() => applyPreset(p.id)}
              >
                {p.label}
              </button>
            {/each}
          </div>
          {#if displayNotice}
            <div class="notice" class:err={displayNoticeIsError} role="status">{displayNotice}</div>
          {/if}
        </div>

        {#if isPhysical}
          <div class="timing-box" class:stale={timingStale}>
            <div class="timing-head">
              <span class="sub-label">時間合わせ (FOH基準)</span>
              <button
                type="button"
                class="recalc-btn"
                disabled={aligning}
                onclick={handleAlignClick}
              >
                {aligning ? '計算中…' : '共通遅延を再計算'}
              </button>
            </div>

            {#if timingError}
              <div class="timing-err" role="status">時間合わせ情報を取得できません: {timingError}</div>
            {:else if !timing}
              <div class="hint">{timingLoading ? '計算中…' : '表示できる情報はありません。'}</div>
            {:else}
              <div class="timing-summary">
                <span>XO <b>{Math.round(timing.crossoverHz)} Hz</b></span>
                <span>位相差 <b>{phaseUnavailable ? '--' : formatDeg1(timing.phaseDiffDeg)}</b></span>
                <span>低下 <b>{phaseUnavailable ? '--' : formatDropDb(timing.dropDb)}</b></span>
                <span>共通 <b>{formatMs2(timing.commonDelayMs)} ms</b></span>
                {#if timingLoading}<span class="timing-loading">更新中…</span>{/if}
              </div>

              {#if guardedNotice}
                <div class="timing-warn" role="status">{guardedNotice}</div>
              {/if}
              {#if currentCancelledNotice}
                <div class="timing-warn" role="status">{currentCancelledNotice}</div>
              {/if}
              {#if cappedNotice}
                <div class="timing-warn" role="status">{cappedNotice}</div>
              {/if}
              {#if driftNotice}
                <div class="timing-warn" role="status">{driftNotice}</div>
              {/if}

              {#if timing.units.length > 0}
                <div class="table-wrap">
                  <table class="timing-table">
                    <thead>
                      <tr>
                        <th>ID</th>
                        <th class="num">設定</th>
                        <th class="num">自動</th>
                        <th class="num">実効</th>
                        <th class="pol">極性</th>
                      </tr>
                    </thead>
                    <tbody>
                      {#each timing.units as u (u.id)}
                        <tr>
                          <td class="id-cell">{u.id}</td>
                          <td class="num">{formatMs2(u.configuredMs)}</td>
                          <td class="num">{formatMs2(u.autoMs)}</td>
                          <td class="num">{formatMs2(u.effectiveMs)}</td>
                          <td class="pol" class:inv={u.inverted}>{u.inverted ? '逆相' : '正相'}</td>
                        </tr>
                      {/each}
                    </tbody>
                  </table>
                </div>
              {/if}

              {#if timing.pairs.length > 0}
                <div class="pair-list">
                  <div class="pair-title">前後ペア (ms)</div>
                  {#each timing.pairs as pair (`${pair.frontId}-${pair.rearId}`)}
                    <div class="pair-row">
                      <span class="pair-id">{pair.frontId} / {pair.rearId}</span>
                      <span class="pair-val">実効 {formatMs2(pair.effectiveDiffMs)}</span>
                      <span class="pair-val muted">間隔 {formatMs2(pair.spacingMs)}</span>
                    </div>
                  {/each}
                </div>
              {/if}
            {/if}
          </div>
        {/if}

        <div class="list-head">
          <span class="sub-label">各台設定（上面図ドラッグと連動）</span>
          <button type="button" class="add-btn" disabled={!canAddSub(subs)} onclick={addSub}>+ 追加</button>
        </div>

        {#if subs.length === 0}
          <div class="empty">サブウーファーがありません。「追加」またはプリセットを選んでください。</div>
        {:else}
          <div class="cards">
            {#each subs as s, i (s.id)}
              {@const pol = subPolarityOf(s)}
              <div class="card">
                <div class="card-head">
                  <strong>{s.id}</strong>
                  <button
                    type="button"
                    class="danger icon"
                    aria-label={`${s.id} を削除`}
                    onclick={() => removeSub(i)}
                  >
                    削除
                  </button>
                </div>

                <div class="coord-grid">
                  <label>
                    <span>x (m)</span>
                    <input
                      type="number"
                      step="0.5"
                      min={-widthM / 2}
                      max={widthM / 2}
                      value={s.x}
                      onchange={(e) => updateCoord(s, 'x', e.currentTarget.value)}
                      aria-label={`${s.id} の x 座標`}
                    />
                  </label>
                  <label>
                    <span>y (m)</span>
                    <input
                      type="number"
                      step="0.5"
                      min={-6}
                      max={depthM}
                      value={s.y}
                      onchange={(e) => updateCoord(s, 'y', e.currentTarget.value)}
                      aria-label={`${s.id} の y 座標`}
                    />
                  </label>
                  <label>
                    <span>z (m)</span>
                    <input
                      type="number"
                      step="0.1"
                      min="0.1"
                      max={ceilM}
                      value={s.z}
                      onchange={(e) => updateCoord(s, 'z', e.currentTarget.value)}
                      aria-label={`${s.id} の z 高さ`}
                    />
                  </label>
                </div>

                <div
                  class="phys-grid"
                  class:dim={!isPhysical}
                  title={isPhysical ? '' : '物理モデル選択時に有効です'}
                >
                  <label>
                    <span>レベル (dB)</span>
                    <input
                      type="number"
                      step="0.5"
                      min={SUB_GAIN_MIN}
                      max={SUB_GAIN_MAX}
                      disabled={!isPhysical}
                      value={subGainOf(s)}
                      onchange={(e) => updateGain(s, e.currentTarget.value)}
                      aria-label={`${s.id} のレベル`}
                    />
                  </label>
                  <label>
                    <span>遅延 (ms)</span>
                    <input
                      type="number"
                      step="0.1"
                      min={SUB_DELAY_MIN}
                      max={SUB_DELAY_MAX}
                      disabled={!isPhysical}
                      value={subDelayOf(s)}
                      onchange={(e) => updateDelay(s, e.currentTarget.value)}
                      aria-label={`${s.id} の遅延`}
                    />
                  </label>
                  <label>
                    <span>極性</span>
                    <button
                      type="button"
                      class="pol-btn"
                      class:inverted={pol === 'inverted'}
                      disabled={!isPhysical}
                      aria-pressed={pol === 'inverted'}
                      aria-label={`${s.id} の極性`}
                      onclick={() => togglePolarity(s)}
                    >
                      {pol === 'inverted' ? '逆相 (Ø)' : '正相'}
                    </button>
                  </label>
                </div>
              </div>
            {/each}
          </div>
        {/if}
      </div>
    {/if}
  </div>
{/if}

<style>
  .sub-editor {
    margin-top: 8px;
    border: 1px solid var(--line);
    border-radius: 5px;
    background: color-mix(in srgb, var(--panel-2) 55%, var(--panel));
    min-width: 0;
  }
  .sub-fold {
    width: 100%;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    background: none;
    border: none;
    border-radius: 5px;
    padding: 6px 8px;
    font-size: 12px;
    font-weight: 600;
    text-align: left;
  }
  .sub-fold:hover { background: var(--panel-2); }
  .badges { display: flex; align-items: center; gap: 4px; flex-shrink: 0; }
  .badge {
    font-size: 10px;
    font-weight: 500;
    padding: 1px 6px;
    border-radius: 999px;
    border: 1px solid var(--line);
    color: var(--text);
    background: var(--bg);
    font-variant-numeric: tabular-nums;
  }
  .badge.muted { color: var(--muted); }
  .sub-body {
    border-top: 1px solid var(--line);
    padding: 8px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .mode-controls { display: flex; flex-direction: column; gap: 6px; }
  .mode-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  .mode-label { font-size: 11px; color: var(--muted); flex-shrink: 0; }
  .seg { display: flex; flex: 1; min-width: 0; }
  .seg button {
    flex: 1;
    min-width: 0;
    padding: 3px 6px;
    font-size: 11px;
    border-radius: 0;
    white-space: nowrap;
  }
  .seg button:first-child { border-radius: 4px 0 0 4px; }
  .seg button:last-child { border-radius: 0 4px 4px 0; margin-left: -1px; }
  .seg button.active { background: var(--accent-dim); border-color: var(--accent); }
  .classic-banner {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    padding: 6px 8px;
    border-radius: 4px;
    border: 1px solid color-mix(in srgb, var(--warn) 55%, var(--line));
    background: color-mix(in srgb, var(--warn) 10%, var(--bg));
    font-size: 11px;
    line-height: 1.4;
    color: var(--text);
  }
  .switch-btn, .recalc-btn {
    padding: 2px 8px;
    font-size: 11px;
    border-color: var(--accent);
    background: var(--accent-dim);
    white-space: nowrap;
  }
  .hint { margin: 0; font-size: 11px; color: var(--muted); line-height: 1.4; }
  .preset-block { display: flex; flex-direction: column; gap: 5px; }
  .sub-label { font-size: 11px; color: var(--muted); }
  .preset-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 5px; }
  .preset-btn { padding: 4px 6px; font-size: 11px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .notice { font-size: 11px; color: var(--ok); line-height: 1.4; word-break: break-word; }
  .notice.err { color: var(--warn); }

  .timing-box {
    border: 1px solid var(--line);
    border-radius: 5px;
    background: var(--bg);
    padding: 7px 8px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }
  .timing-box.stale { opacity: 0.78; }
  .timing-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
  }
  .timing-summary {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 10px;
    font-size: 11px;
    color: var(--muted);
    font-variant-numeric: tabular-nums;
  }
  .timing-summary b { color: var(--text); font-weight: 600; }
  .timing-loading { color: var(--accent); }
  .timing-warn {
    font-size: 11px;
    line-height: 1.4;
    padding: 5px 7px;
    border-radius: 4px;
    border: 1px solid color-mix(in srgb, var(--warn) 55%, var(--line));
    background: color-mix(in srgb, var(--warn) 10%, var(--bg));
    color: var(--text);
    word-break: break-word;
  }
  .timing-err {
    font-size: 11px;
    line-height: 1.4;
    color: var(--danger);
    word-break: break-word;
  }
  .table-wrap { overflow-x: auto; min-width: 0; }
  .timing-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 10.5px;
    font-variant-numeric: tabular-nums;
  }
  .timing-table th, .timing-table td {
    padding: 2px 4px;
    border-bottom: 1px solid color-mix(in srgb, var(--line) 65%, transparent);
    white-space: nowrap;
  }
  .timing-table th { color: var(--muted); font-weight: 500; text-align: left; }
  .timing-table .num { text-align: right; }
  .timing-table .pol { text-align: center; }
  .timing-table .id-cell { color: var(--text); font-weight: 500; }
  .timing-table td.inv { color: var(--warn); }
  .pair-list { display: flex; flex-direction: column; gap: 3px; font-size: 10.5px; font-variant-numeric: tabular-nums; }
  .pair-title { color: var(--muted); }
  .pair-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 8px;
    padding: 2px 4px;
    border-radius: 3px;
    background: var(--panel);
  }
  .pair-id { color: var(--text); font-weight: 500; }
  .pair-val { color: var(--text); }
  .pair-val.muted { color: var(--muted); }

  .list-head { display: flex; align-items: center; justify-content: space-between; gap: 6px; }
  .add-btn { padding: 2px 8px; font-size: 11px; white-space: nowrap; }
  .empty {
    font-size: 11px;
    color: var(--muted);
    padding: 10px 8px;
    text-align: center;
    border: 1px dashed var(--line);
    border-radius: 4px;
  }
  .cards { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
  .card {
    background: var(--panel-2);
    border: 1px solid var(--line);
    border-radius: 5px;
    padding: 6px 7px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }
  .card-head { display: flex; align-items: center; justify-content: space-between; gap: 6px; font-size: 12px; }
  .coord-grid, .phys-grid {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 5px;
    min-width: 0;
  }
  .coord-grid label, .phys-grid label {
    display: flex;
    flex-direction: column;
    gap: 2px;
    font-size: 10px;
    color: var(--muted);
    min-width: 0;
  }
  .coord-grid input, .phys-grid input {
    width: 100%;
    min-width: 0;
    padding: 2px 4px;
    font-size: 11px;
    font-variant-numeric: tabular-nums;
  }
  .pol-btn {
    width: 100%;
    min-width: 0;
    padding: 2px 4px;
    font-size: 11px;
    white-space: nowrap;
  }
  .pol-btn.inverted {
    border-color: var(--warn);
    color: var(--warn);
    background: color-mix(in srgb, var(--warn) 14%, var(--bg));
  }
  .dim { opacity: 0.55; }
</style>
