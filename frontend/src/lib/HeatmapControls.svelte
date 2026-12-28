<script lang="ts">
  import { HEATMAP_HZ_MAX, HEATMAP_HZ_MIN, formatRelativeDb, heatmapCssGradient, heatmapZeroPercent } from './subHeatmap'
  import {
    MAIN_DIFF_DB_MAX,
    MAIN_DIFF_DB_MIN,
    MAIN_HEATMAP_BANDS,
    MAIN_INTERF_DB_MAX,
    MAIN_INTERF_DB_MIN,
    MAIN_LEVEL_DB_MAX,
    MAIN_LEVEL_DB_MIN,
    formatBandLabel,
    mainHeatmapCssGradient,
    mainHeatmapZeroPercent,
    type HeatmapMode,
    type MainMetric,
    type MainSignal,
    type MainTargetOption,
  } from './mainHeatmap'
  interface Props {
    mode: HeatmapMode
    onModeChange: (mode: HeatmapMode) => void
    // サブ(低音)分布
    subHz: number
    onSubHzChange: (hz: number) => void
    subUnavailableReason: string
    subLoading: boolean
    subError: string
    subSeatDb: number | null
    // メインPA分布
    targetOptions: readonly MainTargetOption[]
    mainTargetValue: string
    onMainTargetChange: (value: string) => string
    mainInterfDisabled: boolean
    mainDiffDisabledReason?: string
    mainHz: number
    onMainHzChange: (hz: number) => void
    mainSignal: MainSignal
    onMainSignalChange: (signal: MainSignal) => void
    mainMetric: MainMetric
    onMainMetricChange: (metric: MainMetric) => MainMetric
    mainLoading: boolean
    mainError: string
    mainSeatLoading: boolean
    mainSeatError: string
    mainSeatDb: number | null
    mainFringeNote: string
    mainInterfNote: string
    hasBaseline: boolean
    compareDisabled?: boolean
    baselineNotice: string
    onCaptureBaseline: () => void
    onClearBaseline: () => void
  }

  let {
    mode,
    onModeChange,
    subHz,
    onSubHzChange,
    subUnavailableReason,
    subLoading,
    subError,
    subSeatDb,
    targetOptions,
    mainTargetValue,
    onMainTargetChange,
    mainInterfDisabled,
    mainDiffDisabledReason = '',
    mainHz,
    onMainHzChange,
    mainSignal,
    onMainSignalChange,
    mainMetric,
    onMainMetricChange,
    mainLoading,
    mainError,
    mainSeatLoading,
    mainSeatError,
    mainSeatDb,
    mainFringeNote,
    mainInterfNote,
    hasBaseline,
    compareDisabled = false,
    baselineNotice,
    onCaptureBaseline,
    onClearBaseline,
  }: Props = $props()

  const subGradient = heatmapCssGradient()
  const subZeroPct = heatmapZeroPercent()
  const mainGradient = $derived(mainHeatmapCssGradient(mainMetric))
  const mainZeroPct = $derived(mainHeatmapZeroPercent(mainMetric))
  const mainRangeLabels = $derived.by(() => {
    if (mainMetric === 'interference') {
      return { min: `${MAIN_INTERF_DB_MIN}`, max: `+${MAIN_INTERF_DB_MAX} dB`, note: '打ち消し(負) / 強め合い(正)' }
    }
    if (mainMetric === 'diff') {
      return { min: `${MAIN_DIFF_DB_MIN}`, max: `+${MAIN_DIFF_DB_MAX} dB`, note: '現在 − 比較元' }
    }
    return {
      min: `${MAIN_LEVEL_DB_MIN}`,
      max: `+${MAIN_LEVEL_DB_MAX} dB`,
      note: hasBaseline
        ? '比較元の客席中央・全台・左右別々の音を 0 dB'
        : '客席中央・全台・左右別々の音を 0 dB',
    }
  })
</script>

<div class="hm-bar">
  <label class="hm-mode">
    <span>分布</span>
    <select
      value={mode}
      onchange={(e) => onModeChange(e.currentTarget.value as HeatmapMode)}
      aria-label="会場マップの分布表示"
    >
      <option value="off">なし</option>
      <option value="sub">低音</option>
      <option value="main">メインPA</option>
    </select>
  </label>

  {#if mode === 'sub'}
    {#if subUnavailableReason}
      <span class="hm-status" role="status">{subUnavailableReason}</span>
    {:else}
      <label class="hm-freq">
        <input
          type="range"
          min={HEATMAP_HZ_MIN}
          max={HEATMAP_HZ_MAX}
          step="1"
          value={subHz}
          oninput={(e) => onSubHzChange(parseFloat(e.currentTarget.value))}
          aria-label="低音分布の周波数"
        />
        <span class="hm-hz">{subHz} Hz</span>
      </label>
      <div class="hm-readout">
        <span class="hm-seat" title="リスナー位置での相対音圧(10m・単体・0dB基準)">
          座席 {formatRelativeDb(subSeatDb)}
        </span>
        <div class="hm-legend" aria-label="相対dBの凡例">
          <div class="hm-grad" style={`background:${subGradient}`}></div>
          <div class="hm-ticks">
            <span>-60</span>
            <span class="hm-zero" style={`left:${subZeroPct.toFixed(1)}%`}>0</span>
            <span>+24 dB</span>
          </div>
        </div>
      </div>
      {#if subLoading}
        <span class="hm-status" role="status">更新中…</span>
      {:else if subError}
        <span class="hm-err" title={subError} role="alert">分布を取得できません</span>
      {/if}
    {/if}
  {:else if mode === 'main'}
    <div class="hm-group" role="group" aria-label="メインPA分布の帯域">
      {#each MAIN_HEATMAP_BANDS as hz (hz)}
        <button
          type="button"
          class="hm-chip"
          class:active={mainHz === hz}
          aria-pressed={mainHz === hz}
          onclick={() => onMainHzChange(hz)}
        >
          {formatBandLabel(hz)}
        </button>
      {/each}
    </div>

    <label class="hm-field">
      <span>対象</span>
      <select
        value={mainTargetValue}
        onchange={(e) => {
          const accepted = onMainTargetChange(e.currentTarget.value)
          e.currentTarget.value = accepted
        }}
        aria-label="メインPA分布の対象スピーカー"
      >
        {#each targetOptions as opt (opt.value)}
          <option value={opt.value}>{opt.label}</option>
        {/each}
      </select>
    </label>

    <label class="hm-field">
      <span>信号</span>
      <select
        value={mainSignal}
        onchange={(e) => onMainSignalChange(e.currentTarget.value as MainSignal)}
        aria-label="メインPA分布の信号相関"
      >
        <option value="uncorrelated">左右別々の音</option>
        <option value="identical">左右同じ音</option>
      </select>
    </label>
    <span class="hm-signal-hint">モノラルの曲や中央の歌声は「左右同じ音」に近い</span>

    <label class="hm-field">
      <span>表示</span>
      <select
        value={mainMetric}
        onchange={(e) => {
          const accepted = onMainMetricChange(e.currentTarget.value as MainMetric)
          e.currentTarget.value = accepted
        }}
        aria-label="メインPA分布の表示種別"
      >
        <option value="level">届く大きさ</option>
        <option value="interference" disabled={mainInterfDisabled}>打ち消し</option>
        {#if hasBaseline}
          <option value="diff" disabled={Boolean(mainDiffDisabledReason)} title={mainDiffDisabledReason || undefined}>比較元との差</option>
        {/if}
      </select>
    </label>
    {#if hasBaseline && mainDiffDisabledReason}
      <span class="hm-hint" role="status">比較元との差は無効: {mainDiffDisabledReason}</span>
    {/if}

    <div class="hm-compare">
      <button type="button" class="hm-btn" disabled={compareDisabled} onclick={onCaptureBaseline}>
        いまの配置を比較元にする
      </button>
      {#if hasBaseline}
        <button type="button" class="hm-btn" disabled={compareDisabled} onclick={onClearBaseline}>
          比較元を消す
        </button>
      {/if}
    </div>

    <div class="hm-readout">
      {#if mainSeatLoading}
        <span class="hm-seat" title={mainRangeLabels.note}>座席 --</span>
      {:else if mainSeatError}
        <span class="hm-seat hm-err" title={mainSeatError} role="alert">座席 取得できません</span>
      {:else}
        <span class="hm-seat" title={mainRangeLabels.note}>座席 {formatRelativeDb(mainSeatDb)}</span>
      {/if}

      <div class="hm-legend main" aria-label={`メインPA分布の凡例(${mainRangeLabels.note})`}>
        <div class="hm-grad" style={`background:${mainGradient}`}></div>
        <div class="hm-ticks">
          <span>{mainRangeLabels.min}</span>
          <span class="hm-zero" style={`left:${mainZeroPct.toFixed(1)}%`}>0</span>
          <span>{mainRangeLabels.max}</span>
        </div>
        <div class="hm-note">{mainRangeLabels.note}</div>
      </div>
    </div>

    {#if mainLoading}
      <span class="hm-status" role="status">更新中…</span>
    {:else if mainError}
      <span class="hm-err" title={mainError} role="alert">分布を取得できません</span>
    {/if}
    {#if mainFringeNote}
      <span class="hm-hint" role="status">{mainFringeNote}</span>
    {/if}
    {#if mainInterfNote}
      <span class="hm-hint" role="status">{mainInterfNote}</span>
    {/if}
    {#if baselineNotice}
      <span class="hm-notice" role="status">{baselineNotice}</span>
    {/if}
  {/if}
</div>

<style>
  .hm-bar {
    display: flex;
    flex-wrap: wrap;
    flex-shrink: 0;
    align-items: center;
    gap: 4px 8px;
    padding: 4px 8px;
    background: var(--panel-2);
    border: 1px solid var(--line);
    border-radius: 5px;
    font-size: 11px;
    min-width: 0;
    max-width: 100%;
  }
  .hm-mode,
  .hm-field {
    display: flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
    max-width: 100%;
    white-space: nowrap;
  }
  .hm-mode span {
    font-weight: 600;
  }
  .hm-field span {
    color: var(--muted);
  }
  .hm-bar select {
    font-size: 11px;
    padding: 2px 4px;
    max-width: 140px;
  }
  .hm-group {
    display: flex;
    flex-wrap: wrap;
    gap: 2px;
    min-width: 0;
  }
  .hm-chip {
    font-size: 10px;
    padding: 2px 6px;
    border-radius: 4px;
    border: 1px solid var(--line);
    background: var(--bg);
    color: var(--muted);
  }
  .hm-chip.active {
    color: var(--text);
    border-color: var(--accent);
    background: var(--accent-dim);
  }
  .hm-compare {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    min-width: 0;
  }
  .hm-btn {
    font-size: 10px;
    padding: 2px 7px;
    white-space: nowrap;
    max-width: 100%;
  }
  .hm-freq {
    display: flex;
    align-items: center;
    gap: 6px;
    flex: 1 1 120px;
    min-width: 96px;
  }
  .hm-freq input[type='range'] {
    flex: 1;
    min-width: 50px;
  }
  .hm-hz {
    font-variant-numeric: tabular-nums;
    min-width: 4.5ch;
    text-align: right;
    white-space: nowrap;
  }
  .hm-readout {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 2px 8px;
    min-width: 0;
    max-width: 100%;
  }
  .hm-seat {
    font-variant-numeric: tabular-nums;
    color: var(--text);
    white-space: nowrap;
  }
  .hm-legend {
    display: flex;
    flex-direction: column;
    gap: 1px;
    width: 156px;
    max-width: 100%;
    flex: 0 1 156px;
    min-width: 0;
  }
  .hm-legend.main {
    width: 196px;
    flex-basis: 196px;
  }
  .hm-grad {
    height: 7px;
    border-radius: 3px;
    border: 1px solid var(--line);
  }
  .hm-ticks {
    position: relative;
    display: flex;
    justify-content: space-between;
    font-size: 9px;
    color: var(--muted);
    font-variant-numeric: tabular-nums;
    line-height: 1.1;
  }
  .hm-zero {
    position: absolute;
    transform: translateX(-50%);
  }
  .hm-note {
    font-size: 9px;
    color: var(--muted);
    line-height: 1.15;
    overflow-wrap: anywhere;
  }
  .hm-signal-hint {
    flex-basis: 100%;
    font-size: 10px;
    color: var(--muted);
    line-height: 1.15;
    min-width: 0;
    max-width: 100%;
    overflow-wrap: anywhere;
  }
  .hm-status {
    color: var(--muted);
    max-width: 100%;
  }
  .hm-hint {
    flex-basis: 100%;
    color: var(--muted);
    font-size: 10px;
    line-height: 1.15;
    min-width: 0;
    max-width: 100%;
    overflow-wrap: anywhere;
  }
  .hm-notice {
    color: var(--warn);
    font-size: 10px;
    max-width: 100%;
  }
  .hm-err {
    color: var(--danger);
    max-width: 100%;
  }
</style>
