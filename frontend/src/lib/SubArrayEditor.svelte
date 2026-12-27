<script lang="ts">
  import { project } from '../../wailsjs/go/models'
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

  let {
    hasModelSpec = false,
    hasAlignmentSpec = false,
    modelHiddenByAdvanced = false,
    alignmentHiddenByAdvanced = false,
  }: {
    hasModelSpec?: boolean
    hasAlignmentSpec?: boolean
    modelHiddenByAdvanced?: boolean
    alignmentHiddenByAdvanced?: boolean
  } = $props()

  let open = $state(false)
  let notice = $state('')

  const preset = $derived(app.venues.find((v) => v.id === app.proj?.venue.preset))
  const widthM = $derived(preset?.widthM ?? 20)
  const depthM = $derived(preset?.depthM ?? 20)
  const ceilM = $derived(app.proj && app.proj.reverb.ceilingHeightM > 0 ? app.proj.reverb.ceilingHeightM : 20)
  const subs = $derived(app.proj?.venue.subs ?? [])
  const model = $derived(subModelOf(app.proj?.sub))
  const isPhysical = $derived(isSubPhysical(app.proj?.sub))
  const alignment = $derived(subAlignmentOf(app.proj?.sub))
  const subOff = $derived(app.proj?.sub.enabled !== 'on')

  function setModel(next: SubModel) {
    if (!app.proj) return
    app.proj.sub.model = next
  }

  function setAlignment(next: SubAlignment) {
    if (!app.proj) return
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
    if (!app.proj) return
    const result =
      id === 'cardioid'
        ? buildSubPreset(id, widthM, depthM, {
            mains: app.proj.venue.speakers,
            crossoverHz: app.proj.sub.crossoverHz,
            distanceRolloff: app.proj.spatial.distanceRolloff,
            sampleRate: app.proj.output.sampleRate,
          })
        : buildSubPreset(id, widthM, depthM)
    app.proj.venue.subs = result.subs.map(toProjectSpeaker)
    if (id === 'cardioid') {
      app.proj.sub.model = 'physical'
      app.proj.sub.alignment = 'manual'
      const commonMs = (result.commonDelayMs ?? 0).toFixed(2)
      const diffMs = (result.rearDelayMs ?? 0).toFixed(2)
      const note =
        result.guarded === 'cancelled'
          ? '［相殺］'
          : result.guarded === 'no-mains'
            ? '［メインなし］'
            : result.capped
              ? '［50ms上限］'
              : ''
      notice = `カーディオイド配置を適用しました（共通遅延 ${commonMs} ms${note}・前後差 ${diffMs} ms・後列反転・手動）`
    } else {
      app.proj.sub.alignment = result.alignment
      const label = SUB_PRESET_LABELS.find((p) => p.id === id)?.label ?? id
      notice = `${label}配置を適用しました（${result.subs.length}台・自動FOH整合）`
    }
  }

  function addSub() {
    if (!app.proj || !canAddSub(app.proj.venue.subs)) return
    app.proj.venue.subs = [...app.proj.venue.subs, toProjectSpeaker(createAddedSub(app.proj.venue.subs, widthM))]
    notice = ''
  }

  function removeSub(index: number) {
    if (!app.proj) return
    app.proj.venue.subs = app.proj.venue.subs.filter((_, i) => i !== index)
    notice = ''
  }

  function updateCoord(s: SubSpeakerState, field: 'x' | 'y' | 'z', text: string) {
    const n = parseFloat(text)
    if (!Number.isFinite(n)) return
    if (field === 'x') s.x = clampSubCoordX(n, widthM)
    else if (field === 'y') s.y = clampSubCoordY(n, depthM)
    else s.z = clampSubCoordZ(n, ceilM)
  }

  function updateGain(s: SubSpeakerState, text: string) {
    const n = parseFloat(text)
    if (Number.isFinite(n)) s.subGainDb = clampSubGain(n)
  }

  function updateDelay(s: SubSpeakerState, text: string) {
    const n = parseFloat(text)
    if (Number.isFinite(n)) s.subDelayMs = clampSubDelay(n)
  }

  function togglePolarity(s: SubSpeakerState) {
    if (!isPhysical) return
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
              <button type="button" class="preset-btn" title={p.hint} onclick={() => applyPreset(p.id)}>
                {p.label}
              </button>
            {/each}
          </div>
          {#if notice}
            <div class="notice" role="status">{notice}</div>
          {/if}
        </div>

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
  .switch-btn {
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
  .notice { font-size: 11px; color: var(--ok); line-height: 1.4; }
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
