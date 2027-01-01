<script lang="ts">
  import { flushSync, onDestroy, untrack } from 'svelte'
  import * as Go from '../../wailsjs/go/main/App'
  import { app } from './store.svelte'
  import { clamp } from './format'
  import {
    applyDragShift,
    computeDragShift,
    resolveSuggestViewAction,
    type Point2D,
  } from './suggestHandoff'
  import { groupSideSpeakers, stepSideListener, stepSideSpeakerZ, venueMaxZ } from './sideView'
  import {
    computeLineArrayGeometry,
    computeSideInsetLayout,
    effectiveVertBeamDeg as calcEffectiveVertBeamDeg,
    elementSideQuad,
    formatReachLines,
    formatReachText,
    intersectRayWithEarPlane,
    isLineArrayDetailed,
    isLineArraySingleHorn,
    polygonPointsAttr,
    polylinePointsAttr,
  } from './lineArray'
  import { isSubPhysical, subDelayOf, subGainOf, subPolarityOf } from './subArray'
  import {
    PA_HANDLE_OFFSET_UNITS,
    PA_HANDLE_R_UNITS,
    PA_RECT_H_UNITS,
    PA_RECT_W_UNITS,
    SUB_DOT_R_UNITS,
    SUB_HANDLE_H_UNITS,
    SUB_HANDLE_W_UNITS,
    SUB_RECT_H_UNITS,
    SUB_RECT_W_UNITS,
    applySubDragPosition,
    computeSubHandleLayouts,
    startSubDragOffset,
    type SubDragOffset,
  } from './subHandles'
  import {
    HEATMAP_DEBOUNCE_MS,
    HEATMAP_DEFAULT_HZ,
    HEATMAP_HZ_MAX,
    HEATMAP_HZ_MIN,
    buildHeatmapKey,
    createDebouncedLatest,
    formatRelativeDb,
    heatmapColor,
    heatmapGridSize,
    isSameHeatmapVenue,
    parseHeatmapHz,
    resolveHeatmapDisplay,
    sampleHeatmapDb,
    type HeatmapSnapshot,
    type HeatmapVenueShape,
  } from './subHeatmap'
  import {
    MAIN_HEATMAP_DEFAULT_HZ,
    HEATMAP_MODE_KEY,
    buildMainDisplayKey,
    buildMainRequestKey,
    buildMainSeatRequestKey,
    buildMainTargetOptions,
    computeMainDisplayValues,
    computeMainSeatDisplayDb,
    formatMainTargetValue,
    getMainDiffDisabledReason,
    isSameMainTargetSelection,
    isSingleTargetSelection,
    mainFringeResolutionNote,
    mainHeatmapCanvasSize,
    mainHeatmapColor,
    mainHeatmapGridSize,
    mainInterferenceNote,
    parseHeatmapMode,
    parseMainTargetValue,
    resolveMainTargetRequestFields,
    sampleMainHeatmapDb,
    sanitizeMainMetricForTarget,
    sanitizeMainTarget,
    shouldDiscardBaseline,
    withListenerPos,
    withListenerZ,
    type HeatmapMode,
    type MainHeatmapBaselineMeta,
    type MainMetric,
    type MainSignal,
    type MainTargetSelection,
  } from './mainHeatmap'
  import { MUTE_SOLO_BANNER_TEXT, fillKindLabel, fillKindOf, fillsOfKind, isFillAudible, isSystemMuteOrSoloActive } from './fills'
  import {
    FILL_DOT_R_UNITS,
    FILL_SHAPE_H_UNITS,
    FILL_SHAPE_W_UNITS,
    computeFillHandleLayouts,
    groupSideFills,
    sideFillDisplayY,
    stepFillSideZ,
    stepFillTop,
  } from './fillHandles'
  import HeatmapControls from './HeatmapControls.svelte'
  import type { project, render } from '../../wailsjs/go/models'

  // 上から見た会場 + 下部に側面図(高さ・仰角・PA仰俯角)。
  // 座標系: ステージ中央が原点、x は右、y は客席側(下)、z は床からの高さ(m)。
  // Speaker.aimYawDeg = 0 で客席側(+y)、正で上から見て右回り(Listener.yawDeg と同じ回転方向)。
  const preset = $derived(app.venues.find((v) => v.id === app.proj?.venue.preset))

  const STAGE_DEPTH = 6
  const SNAP = 0.5
  const Z_SNAP = 0.1
  const YAW_SNAP = 5
  const HEATMAP_ON_KEY = 'tottemolive.subHeatmap'
  const HEATMAP_HZ_KEY = 'tottemolive.subHeatmapHz'

  function loadHeatmapMode(): HeatmapMode {
    try {
      return parseHeatmapMode(localStorage.getItem(HEATMAP_MODE_KEY), localStorage.getItem(HEATMAP_ON_KEY))
    } catch {
      return 'off'
    }
  }
  function loadHeatmapHz(): number {
    try {
      return parseHeatmapHz(localStorage.getItem(HEATMAP_HZ_KEY))
    } catch {
      return HEATMAP_DEFAULT_HZ
    }
  }

  let heatmapMode = $state<HeatmapMode>(loadHeatmapMode())
  const heatmapOn = $derived(heatmapMode === 'sub')
  const mainOn = $derived(heatmapMode === 'main')
  let heatmapHz = $state(loadHeatmapHz())
  let heatmapLoading = $state(false)
  let heatmapError = $state('')
  let heatmapData = $state<HeatmapSnapshot | null>(null)

  const subPhysical = $derived(isSubPhysical(app.proj?.sub))
  const subEnabled = $derived(app.proj?.sub.enabled === 'on')
  const subCount = $derived(app.proj?.venue.subs.length ?? 0)
  const heatmapUnavailableReason = $derived(
    !subEnabled
      ? 'サブがオフのため分布を表示できません'
      : subCount === 0
        ? 'サブウーファーが0台のため分布を表示できません'
        : '',
  )

  function setHeatmapMode(next: HeatmapMode) {
    heatmapMode = next
    if (activeSuggestion) {
      app.updateSuggestViewMode(next)
    }
    try {
      localStorage.setItem(HEATMAP_MODE_KEY, next)
      localStorage.setItem(HEATMAP_ON_KEY, next === 'sub' ? 'on' : 'off')
    } catch {
      // 保存できなくても動作には影響しない
    }
    if (next !== 'sub') {
      heatmapCtrl.cancel()
      heatmapLoading = false
      heatmapError = ''
      heatmapData = null
    }
    if (next !== 'main') {
      mainCtrl.cancel()
      mainLoading = false
      mainError = ''
      mainData = null
      mainSeatCtrl.cancel()
      mainSeatLoading = false
      mainSeatError = ''
      mainSeatRaw = null
      mainSeatBaselineRaw = null
    }
  }

  function setHeatmapHz(hz: number) {
    const next = clamp(Math.round(hz), HEATMAP_HZ_MIN, HEATMAP_HZ_MAX)
    heatmapHz = next
    try {
      localStorage.setItem(HEATMAP_HZ_KEY, String(next))
    } catch {
      // 保存できなくても動作には影響しない
    }
  }

  function renderColoredHeatmapUrl(
    values: number[],
    cols: number,
    rows: number,
    widthM: number,
    depthM: number,
    sampleFn: (x: number, y: number) => number | null,
    colorFn: (db: number) => [number, number, number, number],
    size?: { cw: number; ch: number },
  ): string {
    if (values.length !== cols * rows || cols < 1 || rows < 1) return ''
    const maxPx = 128
    const cw = size ? size.cw : (widthM >= depthM ? maxPx : Math.max(32, Math.round((maxPx * widthM) / depthM)))
    const ch = size ? size.ch : (depthM > widthM ? maxPx : Math.max(32, Math.round((maxPx * depthM) / widthM)))
    const canvas = document.createElement('canvas')
    canvas.width = cw
    canvas.height = ch
    const ctx = canvas.getContext('2d')
    if (!ctx) return ''
    const img = ctx.createImageData(cw, ch)
    const d = img.data
    for (let py = 0; py < ch; py++) {
      const y = ((py + 0.5) / ch) * depthM
      for (let px = 0; px < cw; px++) {
        const x = -widthM / 2 + ((px + 0.5) / cw) * widthM
        const db = sampleFn(x, y)
        const [r, g, b, a] = colorFn(db ?? -60)
        const off = (py * cw + px) * 4
        d[off] = r
        d[off + 1] = g
        d[off + 2] = b
        d[off + 3] = a
      }
    }
    ctx.putImageData(img, 0, 0)
    return canvas.toDataURL('image/png')
  }

  function renderHeatmapUrl(values: number[], cols: number, rows: number, widthM: number, depthM: number): string {
    return renderColoredHeatmapUrl(
      values,
      cols,
      rows,
      widthM,
      depthM,
      (x, y) => sampleHeatmapDb(values, cols, rows, widthM, depthM, x, y),
      (db) => heatmapColor(db, 175),
    )
  }

  function renderMainHeatmapUrl(
    values: number[],
    cols: number,
    rows: number,
    widthM: number,
    depthM: number,
    metric: MainMetric,
  ): string {
    return renderColoredHeatmapUrl(
      values,
      cols,
      rows,
      widthM,
      depthM,
      (x, y) => sampleMainHeatmapDb(values, cols, rows, widthM, depthM, x, y, metric),
      (db) => mainHeatmapColor(db, metric, 175),
      mainHeatmapCanvasSize(cols, rows, widthM, depthM),
    )
  }

  type HeatmapReq = {
    key: string
    presetId: string
    proj: project.Project
    hz: number
    cols: number
    rows: number
    widthM: number
    depthM: number
  }

  const heatmapCtrl = createDebouncedLatest<HeatmapReq, number[]>(
    HEATMAP_DEBOUNCE_MS,
    (req) => Go.SubHeatmap(req.proj, req.hz, req.cols, req.rows),
    {
      onStart: () => {
        heatmapLoading = true
        heatmapError = ''
      },
      onResult: (values, req) => {
        if (!heatmapOn || req.key !== heatmapKey) return
        heatmapLoading = false
        if (!Array.isArray(values) || values.length !== req.cols * req.rows) {
          heatmapData = null
          heatmapError = '分布データが不正です'
          return
        }
        heatmapError = ''
        const url = renderHeatmapUrl(values, req.cols, req.rows, req.widthM, req.depthM)
        heatmapData = {
          key: req.key,
          presetId: req.presetId,
          values,
          cols: req.cols,
          rows: req.rows,
          widthM: req.widthM,
          depthM: req.depthM,
          url,
        }
      },
      onError: (err, req) => {
        if (!heatmapOn || req.key !== heatmapKey) return
        heatmapLoading = false
        heatmapData = null
        heatmapError = err instanceof Error ? err.message : String(err)
      },
    },
  )

  const heatmapVenue = $derived<HeatmapVenueShape | null>(
    preset ? { presetId: preset.id, widthM: preset.widthM, depthM: preset.depthM } : null,
  )

  const heatmapKey = $derived.by(() => {
    if (!heatmapOn || !app.proj || !preset || heatmapUnavailableReason) return ''
    const { cols, rows } = heatmapGridSize(preset.widthM, preset.depthM)
    return buildHeatmapKey(app.proj, heatmapHz, preset.widthM, preset.depthM, cols, rows)
  })

  $effect(() => {
    if (!heatmapOn || !heatmapKey) {
      heatmapCtrl.cancel()
      heatmapLoading = false
      heatmapError = ''
      heatmapData = null
      return
    }
    const p = untrack(() => app.proj)
    const pr = untrack(() => preset)
    const venue = untrack(() => heatmapVenue)
    if (!p || !pr || !venue) return
    const cur = untrack(() => heatmapData)
    if (cur && cur.key === heatmapKey && isSameHeatmapVenue(cur, venue)) {
      heatmapCtrl.cancel()
      heatmapError = ''
      heatmapLoading = false
      return
    }
    // 同じ会場形状なら更新完了まで旧分布を薄く残し、別形状なら即消去する
    if (cur && !isSameHeatmapVenue(cur, venue)) {
      heatmapData = null
    }
    heatmapError = ''
    heatmapLoading = true
    const { cols, rows } = heatmapGridSize(pr.widthM, pr.depthM)
    const snapProj = untrack(() => $state.snapshot(p) as project.Project)
    heatmapCtrl.schedule({
      key: heatmapKey,
      presetId: venue.presetId,
      proj: snapProj,
      hz: heatmapHz,
      cols,
      rows,
      widthM: pr.widthM,
      depthM: pr.depthM,
    })
  })

  onDestroy(() => {
    heatmapCtrl.cancel()
    mainCtrl.cancel()
    mainSeatCtrl.cancel()
  })

  // --- メインPA直接音分布 ---
  let mainHz = $state(MAIN_HEATMAP_DEFAULT_HZ)
  let mainTarget = $state<MainTargetSelection>({ kind: 'all' })
  let mainSignal = $state<MainSignal>('uncorrelated')
  let mainMetric = $state<MainMetric>('level')
  let mainLoading = $state(false)
  let mainError = $state('')
  let mainData = $state<HeatmapSnapshot | null>(null)
  let mainRaw = $state<{ reqKey: string; res: render.MainHeatmap } | null>(null)
  let mainBaseline = $state<{ meta: MainHeatmapBaselineMeta; proj: project.Project } | null>(null)
  let mainBaselineRaw = $state<{ reqKey: string; res: render.MainHeatmap } | null>(null)
  let mainSeatLoading = $state(false)
  let mainSeatError = $state('')
  let mainSeatRaw = $state<{ reqKey: string; res: render.MainSeatLevel } | null>(null)
  let mainSeatBaselineRaw = $state<{ reqKey: string; res: render.MainSeatLevel } | null>(null)
  let baselineNotice = $state('')

  const muteSoloActive = $derived(isSystemMuteOrSoloActive(app.proj?.venue))
  const mainInterfDisabled = $derived(isSingleTargetSelection(mainTarget))

  const activeSuggestion = $derived(
    app.arraySuggestion && !app.arraySuggestion.res.unavailable ? app.arraySuggestion : null,
  )
  const displayProj = $derived(activeSuggestion ? activeSuggestion.res.project : app.proj)
  const mainReqFields = $derived(
    resolveMainTargetRequestFields(mainTarget, displayProj?.venue.speakers ?? [], displayProj?.venue.fills) ?? {
      target: '',
      speakerIndex: -1,
    },
  )
  const mainTargetOptions = $derived(
    buildMainTargetOptions(displayProj?.venue.speakers ?? [], displayProj?.venue.fills),
  )
  const mainTargetValue = $derived(formatMainTargetValue(mainTarget))
  const activeMainBaseline = $derived<{ meta: MainHeatmapBaselineMeta; proj: project.Project } | null>(
    activeSuggestion
      ? {
          meta: {
            presetId: activeSuggestion.baseProj.venue.preset,
            resetSeq: activeSuggestion.resetSeq,
            speakerCount: activeSuggestion.baseProj.venue.speakers.length,
          },
          proj: activeSuggestion.baseProj,
        }
      : mainBaseline,
  )
  const mainDiffDisabledReason = $derived(
    getMainDiffDisabledReason(mainTarget, activeMainBaseline?.proj.venue),
  )
  const mainBaselineReqFields = $derived(
    activeMainBaseline
      ? resolveMainTargetRequestFields(mainTarget, activeMainBaseline.proj.venue.speakers, activeMainBaseline.proj.venue.fills)
      : null,
  )

  function switchHeatmapModeTemp(next: HeatmapMode) {
    heatmapMode = next
    if (next !== 'sub') {
      heatmapCtrl.cancel()
      heatmapLoading = false
      heatmapError = ''
      heatmapData = null
    }
    if (next !== 'main') {
      mainCtrl.cancel()
      mainLoading = false
      mainError = ''
      mainData = null
      mainSeatCtrl.cancel()
      mainSeatLoading = false
      mainSeatError = ''
      mainSeatRaw = null
      mainSeatBaselineRaw = null
    }
  }

  // 角度提案の開始・適用・作り直し・キャンセル/破棄に応じて分布表示と比較元を切り替える
  $effect(() => {
    void app.appliedBaseline
    const sug = activeSuggestion
    untrack(() => {
      const consumed = app.consumeAppliedBaseline()
      const action = resolveSuggestViewAction(consumed, sug !== null, app.suggestViewSnapshot, {
        mode: heatmapMode,
        baseline: mainBaseline,
        baselineRaw: mainBaselineRaw,
        seatBaselineRaw: mainSeatBaselineRaw,
        metric: mainMetric,
      })
      if (action.type === 'apply') {
        app.suggestViewSnapshot = null
        mainBaseline = action.baseline
        mainBaselineRaw = null
        mainSeatBaselineRaw = null
        baselineNotice = ''
        if (heatmapMode !== action.targetMode) {
          switchHeatmapModeTemp(action.targetMode)
        }
        return
      }
      if (action.type === 'enter') {
        app.suggestViewSnapshot = action.savedSnapshot
        mainBaselineRaw = null
        mainSeatBaselineRaw = null
        baselineNotice = ''
        if (heatmapMode !== action.targetMode) {
          switchHeatmapModeTemp(action.targetMode)
        }
        return
      }
      if (action.type === 'remount') {
        if (heatmapMode !== action.targetMode) {
          switchHeatmapModeTemp(action.targetMode)
        }
        return
      }
      if (action.type === 'exit') {
        app.suggestViewSnapshot = null
        const prev = action.restored
        mainBaseline = prev.baseline
        mainBaselineRaw = prev.baselineRaw
        mainSeatBaselineRaw = prev.seatBaselineRaw
        const prevDiffDisabled = Boolean(getMainDiffDisabledReason(mainTarget, prev.baseline?.proj.venue))
        mainMetric = sanitizeMainMetricForTarget(prev.metric, mainTarget, prev.baseline !== null, prevDiffDisabled)
        if (heatmapMode !== prev.mode) {
          switchHeatmapModeTemp(prev.mode)
        }
      }
    })
  })

  // 補助スピーカー追加時: 既に比較元が決まっていればそのまま、なければ追加前を比較元にする
  $effect(() => {
    void app.pendingFillBaseline
    untrack(() => {
      const pending = app.consumePendingFillBaseline()
      if (!pending || activeSuggestion) return
      if (mainBaseline === null) {
        mainBaseline = {
          meta: {
            presetId: pending.presetId,
            resetSeq: pending.resetSeq,
            speakerCount: pending.proj.venue.speakers.length,
            fillCount: pending.proj.venue.fills?.length ?? 0,
          },
          proj: pending.proj,
        }
        mainBaselineRaw = null
        mainSeatBaselineRaw = null
        baselineNotice = ''
      }
    })
  })

  // 会場プリセット変更・別プロジェクト読込・新規作成で比較元を破棄
  $effect(() => {
    const presetId = preset?.id ?? ''
    const resetSeq = app.layoutResetSeq
    const base = untrack(() => mainBaseline)
    if (base && shouldDiscardBaseline(base.meta, presetId, resetSeq)) {
      mainBaseline = null
      mainBaselineRaw = null
      mainSeatBaselineRaw = null
      baselineNotice = '会場変更または読込のため比較元を解除しました'
      if (untrack(() => mainMetric) === 'diff') {
        mainMetric = 'level'
      }
    }
  })

  // 現在のスピーカー・フィル一覧(ID)に対象を合わせる。比較元に無い台も選択は保ち、「比較元との差」だけ無効にする。
  $effect(() => {
    const curSpeakers = displayProj?.venue.speakers ?? []
    const curFills = displayProj?.venue.fills
    const curTarget = untrack(() => mainTarget)
    const nextTarget = sanitizeMainTarget(curTarget, curSpeakers, curFills)
    if (!isSameMainTargetSelection(nextTarget, curTarget)) {
      mainTarget = nextTarget
    }
    const diffDisabled = Boolean(getMainDiffDisabledReason(nextTarget, activeMainBaseline?.proj.venue))
    const nextMetric = sanitizeMainMetricForTarget(
      untrack(() => mainMetric),
      nextTarget,
      activeMainBaseline !== null,
      diffDisabled,
    )
    if (nextMetric !== untrack(() => mainMetric)) {
      mainMetric = nextMetric
    }
  })

  function captureBaseline() {
    if (activeSuggestion || !app.proj || !preset) return
    mainBaseline = {
      meta: {
        presetId: preset.id,
        resetSeq: app.layoutResetSeq,
        speakerCount: app.proj.venue.speakers.length,
        fillCount: app.proj.venue.fills?.length ?? 0,
      },
      proj: $state.snapshot(app.proj) as project.Project,
    }
    mainBaselineRaw = null
    mainSeatBaselineRaw = null
    baselineNotice = ''
  }

  function clearBaseline() {
    if (activeSuggestion) return
    mainBaseline = null
    mainBaselineRaw = null
    mainSeatBaselineRaw = null
    baselineNotice = ''
    if (mainMetric === 'diff') mainMetric = 'level'
  }

  function setMainTargetValue(val: string): string {
    const parsed = parseMainTargetValue(val)
    const nextTarget = sanitizeMainTarget(parsed, displayProj?.venue.speakers ?? [], displayProj?.venue.fills)
    mainTarget = nextTarget
    const diffDisabled = Boolean(getMainDiffDisabledReason(nextTarget, activeMainBaseline?.proj.venue))
    const nextMetric = sanitizeMainMetricForTarget(mainMetric, nextTarget, activeMainBaseline !== null, diffDisabled)
    if (nextMetric !== mainMetric) mainMetric = nextMetric
    return formatMainTargetValue(nextTarget)
  }

  function setMainMetric(metric: MainMetric): MainMetric {
    const next = sanitizeMainMetricForTarget(
      metric,
      mainTarget,
      activeMainBaseline !== null,
      Boolean(mainDiffDisabledReason),
    )
    mainMetric = next
    return next
  }

  const mainGrid = $derived(
    preset ? mainHeatmapGridSize(preset.widthM, preset.depthM, mainReqFields.speakerIndex, mainSignal) : { cols: 17, rows: 17 },
  )
  const mainReq = $derived<render.MainHeatmapRequest>({
    hz: mainHz,
    cols: mainGrid.cols,
    rows: mainGrid.rows,
    speakerIndex: mainReqFields.speakerIndex,
    target: mainReqFields.target || undefined,
    fillIndex: mainReqFields.fillIndex,
    signal: mainSignal,
  })
  const mainBaselineReq = $derived<render.MainHeatmapRequest>(
    mainBaselineReqFields
      ? {
          hz: mainHz,
          cols: mainGrid.cols,
          rows: mainGrid.rows,
          speakerIndex: mainBaselineReqFields.speakerIndex,
          target: mainBaselineReqFields.target || undefined,
          fillIndex: mainBaselineReqFields.fillIndex,
          signal: mainSignal,
        }
      : {
          // 比較元に対象の単体スピーカー/フィルが無い場合は、メイン基準点 RefDb だけを取得する
          hz: mainHz,
          cols: mainGrid.cols,
          rows: mainGrid.rows,
          speakerIndex: -1,
          target: 'main',
          signal: mainSignal,
        },
  )
  const mainReqKey = $derived.by(() => {
    if (!mainOn || !displayProj || !preset) return ''
    return buildMainRequestKey(displayProj, mainReq, preset.widthM, preset.depthM)
  })
  const mainBaselineReqKey = $derived.by(() => {
    if (!mainOn || !activeMainBaseline || !displayProj || !preset) return ''
    return buildMainRequestKey(
      withListenerZ(activeMainBaseline.proj, displayProj.listener.z),
      mainBaselineReq,
      preset.widthM,
      preset.depthM,
    )
  })
  const mainDisplayKey = $derived(buildMainDisplayKey(mainReqKey, mainBaselineReqKey, mainMetric))
  const mainSeatReqKey = $derived.by(() => {
    if (!mainOn || !displayProj || !preset) return ''
    return buildMainSeatRequestKey(displayProj, mainReq, preset.widthM, preset.depthM)
  })
  const mainSeatBaselineReqKey = $derived.by(() => {
    if (!mainOn || !activeMainBaseline || !displayProj || !preset) return ''
    return buildMainSeatRequestKey(
      withListenerPos(activeMainBaseline.proj, displayProj.listener),
      mainBaselineReq,
      preset.widthM,
      preset.depthM,
    )
  })
  const mainSeatCombinedKey = $derived(
    mainOn && mainSeatReqKey ? JSON.stringify([mainSeatReqKey, mainSeatBaselineReqKey]) : '',
  )
  const mainFringeNote = $derived(
    preset && !isSingleTargetSelection(mainTarget)
      ? mainFringeResolutionNote(mainReqFields.speakerIndex, mainSignal, preset.widthM, preset.depthM, mainGrid.cols, mainGrid.rows)
      : '',
  )
  const mainInterfNote = $derived.by(() => {
    if (isSingleTargetSelection(mainTarget)) return ''
    const totalCount =
      mainTarget.kind === 'main'
        ? (displayProj?.venue.speakers.length ?? 0)
        : mainTarget.kind === 'fill'
          ? (displayProj?.venue.fills?.length ?? 0)
          : mainTarget.kind === 'fillKind'
          ? fillsOfKind(displayProj?.venue.fills, mainTarget.fillKind).length
          : (displayProj?.venue.speakers.length ?? 0) + (displayProj?.venue.fills?.length ?? 0)
    return mainInterferenceNote(mainMetric, mainSignal, mainReqFields.speakerIndex, totalCount)
  })

  type MainReqArgs = {
    displayKey: string
    reqKey: string
    baselineReqKey: string
    presetId: string
    proj: project.Project
    baselineProj: project.Project | null
    req: render.MainHeatmapRequest
    baselineReq: render.MainHeatmapRequest
    metric: MainMetric
    widthM: number
    depthM: number
  }
  type MainReqResult = {
    current: render.MainHeatmap
    baseline: render.MainHeatmap | null
  }

  function applyMainSnapshot(
    displayKey: string,
    presetId: string,
    widthM: number,
    depthM: number,
    metric: MainMetric,
    current: render.MainHeatmap,
    baseline: render.MainHeatmap | null,
  ) {
    const values = computeMainDisplayValues(current, baseline, metric)
    if (!values) {
      mainData = null
      mainError = '分布データが不正です'
      return
    }
    mainError = ''
    const url = renderMainHeatmapUrl(values, current.cols, current.rows, widthM, depthM, metric)
    mainData = {
      key: displayKey,
      presetId,
      values,
      cols: current.cols,
      rows: current.rows,
      widthM,
      depthM,
      url,
    }
  }

  const mainCtrl = createDebouncedLatest<MainReqArgs, MainReqResult>(
    HEATMAP_DEBOUNCE_MS,
    async (args) => {
      const cachedBase = args.baselineProj && args.baselineReqKey && mainBaselineRaw?.reqKey === args.baselineReqKey
        ? mainBaselineRaw.res
        : null
      const cachedCur = mainRaw?.reqKey === args.reqKey ? mainRaw.res : null
      const [current, baseline] = await Promise.all([
        cachedCur ? Promise.resolve(cachedCur) : Go.MainHeatmap(args.proj, args.req),
        args.baselineProj
          ? (cachedBase ? Promise.resolve(cachedBase) : Go.MainHeatmap(args.baselineProj, args.baselineReq))
          : Promise.resolve(null),
      ])
      return { current, baseline }
    },
    {
      onStart: () => {
        mainLoading = true
        mainError = ''
      },
      onResult: (result, args) => {
        if (!mainOn || args.reqKey !== mainReqKey || args.baselineReqKey !== mainBaselineReqKey) return
        mainLoading = false
        mainRaw = { reqKey: args.reqKey, res: result.current }
        if (result.baseline && args.baselineReqKey) {
          mainBaselineRaw = { reqKey: args.baselineReqKey, res: result.baseline }
        }
        applyMainSnapshot(mainDisplayKey, args.presetId, args.widthM, args.depthM, mainMetric, result.current, result.baseline)
      },
      onError: (err, args) => {
        if (!mainOn || args.reqKey !== mainReqKey || args.baselineReqKey !== mainBaselineReqKey) return
        mainLoading = false
        mainData = null
        mainError = err instanceof Error ? err.message : String(err)
      },
    },
  )

  $effect(() => {
    if (!mainOn || !mainDisplayKey) {
      mainCtrl.cancel()
      mainLoading = false
      mainError = ''
      mainData = null
      return
    }
    const p = untrack(() => displayProj)
    const pr = untrack(() => preset)
    const venue = untrack(() => heatmapVenue)
    if (!p || !pr || !venue) return

    const curRaw = untrack(() => mainRaw)
    const baseRaw = untrack(() => mainBaselineRaw)
    const curBase = untrack(() => activeMainBaseline)
    const metric = untrack(() => mainMetric)
    const reqKey = untrack(() => mainReqKey)
    const baseReqKey = untrack(() => mainBaselineReqKey)
    const needBase = curBase !== null
    if (curRaw && curRaw.reqKey === reqKey && (!needBase || (baseRaw && baseRaw.reqKey === baseReqKey))) {
      mainCtrl.cancel()
      mainLoading = false
      applyMainSnapshot(mainDisplayKey, venue.presetId, pr.widthM, pr.depthM, metric, curRaw.res, needBase ? baseRaw!.res : null)
      return
    }

    const cur = untrack(() => mainData)
    if (cur && !isSameHeatmapVenue(cur, venue)) {
      mainData = null
    }
    mainError = ''
    mainLoading = true
    const req = untrack(() => ({ ...mainReq }))
    const baselineReq = untrack(() => ({ ...mainBaselineReq }))
    const snapProj = untrack(() => $state.snapshot(p) as project.Project)
    const snapBase = curBase ? untrack(() => $state.snapshot(curBase.proj) as project.Project) : null
    mainCtrl.schedule({
      displayKey: mainDisplayKey,
      reqKey,
      baselineReqKey: baseReqKey,
      presetId: venue.presetId,
      proj: snapProj,
      baselineProj: snapBase ? withListenerZ(snapBase, snapProj.listener.z) : null,
      req,
      baselineReq,
      metric,
      widthM: pr.widthM,
      depthM: pr.depthM,
    })
  })

  type MainSeatReqArgs = {
    reqKey: string
    baselineReqKey: string
    proj: project.Project
    baselineProj: project.Project | null
    req: render.MainHeatmapRequest
    baselineReq: render.MainHeatmapRequest
  }
  type MainSeatReqResult = {
    current: render.MainSeatLevel
    baseline: render.MainSeatLevel | null
  }

  const mainSeatCtrl = createDebouncedLatest<MainSeatReqArgs, MainSeatReqResult>(
    HEATMAP_DEBOUNCE_MS,
    async (args) => {
      const cachedBase =
        args.baselineProj && args.baselineReqKey && mainSeatBaselineRaw?.reqKey === args.baselineReqKey
          ? mainSeatBaselineRaw.res
          : null
      const cachedCur = mainSeatRaw?.reqKey === args.reqKey ? mainSeatRaw.res : null
      const [current, baseline] = await Promise.all([
        cachedCur ? Promise.resolve(cachedCur) : Go.MainSeatLevel(args.proj, args.req),
        args.baselineProj
          ? cachedBase
            ? Promise.resolve(cachedBase)
            : Go.MainSeatLevel(args.baselineProj, args.baselineReq)
          : Promise.resolve(null),
      ])
      return { current, baseline }
    },
    {
      onStart: () => {
        mainSeatLoading = true
        mainSeatError = ''
      },
      onResult: (result, args) => {
        if (!mainOn || args.reqKey !== mainSeatReqKey || args.baselineReqKey !== mainSeatBaselineReqKey) return
        mainSeatLoading = false
        mainSeatError = ''
        mainSeatRaw = { reqKey: args.reqKey, res: result.current }
        if (result.baseline && args.baselineReqKey) {
          mainSeatBaselineRaw = { reqKey: args.baselineReqKey, res: result.baseline }
        }
      },
      onError: (err, args) => {
        if (!mainOn || args.reqKey !== mainSeatReqKey || args.baselineReqKey !== mainSeatBaselineReqKey) return
        mainSeatLoading = false
        mainSeatError = err instanceof Error ? err.message : String(err)
      },
    },
  )

  $effect(() => {
    if (!mainOn || !mainSeatCombinedKey) {
      mainSeatCtrl.cancel()
      mainSeatLoading = false
      mainSeatError = ''
      return
    }
    const p = untrack(() => displayProj)
    const pr = untrack(() => preset)
    if (!p || !pr) return

    const reqKey = untrack(() => mainSeatReqKey)
    const baseReqKey = untrack(() => mainSeatBaselineReqKey)
    const curBase = untrack(() => activeMainBaseline)
    const curRaw = untrack(() => mainSeatRaw)
    const baseRaw = untrack(() => mainSeatBaselineRaw)
    const needBase = curBase !== null
    if (curRaw && curRaw.reqKey === reqKey && (!needBase || (baseRaw && baseRaw.reqKey === baseReqKey))) {
      mainSeatCtrl.cancel()
      mainSeatLoading = false
      mainSeatError = ''
      return
    }

    mainSeatError = ''
    mainSeatLoading = true
    const req = untrack(() => ({ ...mainReq, cols: 0, rows: 0 }))
    const baselineReq = untrack(() => ({ ...mainBaselineReq, cols: 0, rows: 0 }))
    const snapProj = untrack(() => $state.snapshot(p) as project.Project)
    const snapBase = curBase ? untrack(() => $state.snapshot(curBase.proj) as project.Project) : null
    mainSeatCtrl.schedule({
      reqKey,
      baselineReqKey: baseReqKey,
      proj: snapProj,
      baselineProj: snapBase ? withListenerPos(snapBase, snapProj.listener) : null,
      req,
      baselineReq,
    })
  })

  const heatmapDisplay = $derived(
    resolveHeatmapDisplay(heatmapData, {
      enabled: heatmapOn,
      unavailableReason: heatmapUnavailableReason,
      error: heatmapError,
      currentKey: heatmapKey,
      venue: heatmapVenue,
    }),
  )

  const mainDisplay = $derived(
    resolveHeatmapDisplay(mainData, {
      enabled: mainOn,
      unavailableReason: '',
      error: mainError,
      currentKey: mainDisplayKey,
      venue: heatmapVenue,
    }),
  )

  const activeDisplay = $derived(mainOn ? mainDisplay : heatmapDisplay)

  const listenerRelDb = $derived(
    heatmapDisplay.fresh && app.proj
      ? sampleHeatmapDb(
          heatmapDisplay.fresh.values,
          heatmapDisplay.fresh.cols,
          heatmapDisplay.fresh.rows,
          heatmapDisplay.fresh.widthM,
          heatmapDisplay.fresh.depthM,
          app.proj.listener.x,
          app.proj.listener.y,
        )
      : null,
  )

  const listenerMainDb = $derived.by(() => {
    if (!mainOn || !mainSeatCombinedKey || mainSeatLoading || mainSeatError) return null
    if (!mainSeatRaw || mainSeatRaw.reqKey !== mainSeatReqKey) return null
    if (activeMainBaseline !== null && (!mainSeatBaselineRaw || mainSeatBaselineRaw.reqKey !== mainSeatBaselineReqKey)) {
      return null
    }
    return computeMainSeatDisplayDb(mainSeatRaw.res, activeMainBaseline ? mainSeatBaselineRaw!.res : null, mainMetric)
  })

  const activeSeatDb = $derived(mainOn ? listenerMainDb : listenerRelDb)

  const view = $derived.by(() => {
    const w = preset?.widthM ?? 80
    const d = preset?.depthM ?? 70
    const pad = Math.max(w, d) * 0.04
    return { x: -w / 2 - pad, y: -STAGE_DEPTH - pad, w: w + pad * 2, h: d + STAGE_DEPTH + pad * 2 }
  })
  const unit = $derived(Math.max(view.w, view.h) / 60)
  const stageW = $derived(Math.min((preset?.widthM ?? 80) * 0.5, 30))
  const snap = (v: number, step = SNAP) => Math.round(v / step) * step

  const sideMaxZ = $derived.by(() => {
    const ceil = app.proj?.reverb.ceilingHeightM ?? 0
    const spkMax = Math.max(10, ...(app.proj?.venue.speakers.map((s) => s.z + 2) ?? [10]))
    const fillMax = Math.max(0, ...(app.proj?.venue.fills?.map((f) => f.z + 2) ?? [0]))
    const lisMax = (app.proj?.listener.z ?? 1.2) + 2
    return Math.max(ceil > 0 ? ceil + 2 : 0, spkMax, fillMax, lisMax, 8)
  })
  const sideView = $derived.by(() => {
    const d = preset?.depthM ?? 70
    const padX = Math.max(d * 0.05, 2)
    const padY = Math.max(sideMaxZ * 0.1, 1)
    return { x: -STAGE_DEPTH - padX, y: -sideMaxZ - padY, w: d + STAGE_DEPTH + padX * 2, h: sideMaxZ + padY * 2 }
  })
  const sideUnit = $derived(sideView.h / 24)

  let svg = $state<SVGSVGElement>()
  let sideSvg = $state<SVGSVGElement>()
  type Target =
    | { kind: 'listener' }
    | { kind: 'speaker'; index: number }
    | { kind: 'speakerAim'; index: number }
    | { kind: 'sub'; index: number }
    | { kind: 'fill'; index: number }
    | { kind: 'yaw' }
    | { kind: 'sideListener' }
    | { kind: 'sideSpeaker'; indices: number[] }
    | { kind: 'sideFill'; indices: number[] }
  let drag = $state<Target | null>(null)
  let dragPointerId: number | null = null
  let dragShift: Point2D = { x: 0, y: 0 }
  let subDragOffset = $state<SubDragOffset | null>(null)
  let subDragCrowded = $state(false)
  let fillDragOffset = $state<SubDragOffset | null>(null)
  let fillDragCrowded = $state(false)
  let tip = $state('')
  const sideCeil = $derived(venueMaxZ(displayProj?.reverb.ceilingHeightM))
  const sideSpeakerGroups = $derived(displayProj ? groupSideSpeakers(displayProj.venue.speakers) : [])
  const sideFillGroups = $derived(displayProj?.venue.fills ? groupSideFills(displayProj.venue.fills) : [])
  const paDetailed = $derived(isLineArrayDetailed(displayProj?.spatial.paDirectivity))
  const paDetailedSingleHorn = $derived(paDetailed && isLineArraySingleHorn(displayProj?.spatial))
  let focusedSideSpeakerId = $state('')
  const detailedGeometries = $derived.by(() => {
    if (!paDetailed || !displayProj) return []
    const sp = displayProj.spatial
    return displayProj.venue.speakers.map((s) => ({
      speaker: s,
      geom: computeLineArrayGeometry({
        x: s.x,
        y: s.y,
        z: s.z,
        aimYawDeg: s.aimYawDeg ?? 0,
        aimTiltDeg: s.aimTiltDeg ?? 0,
        arrayElements: sp.arrayElements,
        arrayLengthM: sp.arrayLengthM,
        arraySplayDeg: sp.arraySplayDeg,
        arrayCurve: sp.arrayCurve,
      }),
    }))
  })
  const focusedDetail = $derived.by(() => {
    if (!paDetailed || detailedGeometries.length === 0) return null
    const found = detailedGeometries.find((d) => d.speaker.id === focusedSideSpeakerId) ?? detailedGeometries[0]
    return {
      ...found,
      layout: computeSideInsetLayout(found.geom, found.speaker.y, found.speaker.z),
    }
  })
  function selectFocusedFromGroup(speakers: readonly project.Speaker[]) {
    if (speakers.length === 0) return
    if (speakers.some((s) => s.id === focusedSideSpeakerId)) return
    focusedSideSpeakerId = speakers[0].id
  }
  const subBounds = $derived({
    minX: view.x,
    maxX: view.x + view.w,
    minY: view.y,
    maxY: view.y + view.h,
  })
  const subLayouts = $derived(
    app.proj ? computeSubHandleLayouts(app.proj.venue.subs, app.proj.venue.speakers, unit, subBounds) : [],
  )
  const fillLayouts = $derived(
    app.proj?.venue.fills
      ? computeFillHandleLayouts(app.proj.venue.fills, app.proj.venue.speakers, app.proj.venue.subs, unit, subBounds)
      : [],
  )

  function displayFill(i: number) {
    const base = fillLayouts[i]
    if (!base) return null
    if (drag?.kind === 'fill' && drag.index === i && fillDragOffset) {
      return {
        ...base,
        crowded: fillDragCrowded,
        hx: base.x + fillDragOffset.displayDx,
        hy: base.y + fillDragOffset.displayDy,
      }
    }
    return base
  }

  function displaySub(i: number) {
    const base = subLayouts[i]
    if (!base) return null
    if (drag?.kind === 'sub' && drag.index === i && subDragOffset) {
      return {
        ...base,
        crowded: subDragCrowded,
        hx: base.x + subDragOffset.displayDx,
        hy: base.y + subDragOffset.displayDy,
      }
    }
    return base
  }

  function toWorld(el: SVGSVGElement, e: PointerEvent): { x: number; y: number } {
    const ctm = el.getScreenCTM()
    if (!ctm) return { x: 0, y: 0 }
    const pt = el.createSVGPoint()
    pt.x = e.clientX
    pt.y = e.clientY
    const p = pt.matrixTransform(ctm.inverse())
    return { x: p.x, y: p.y }
  }

  function moveListener(x: number, y: number) {
    if (!app.proj || !preset) return
    app.proj.listener.x = clamp(snap(x), -preset.widthM / 2, preset.widthM / 2)
    app.proj.listener.y = clamp(snap(y), 0, preset.depthM)
  }

  function movePA(kind: 'speaker' | 'sub' | 'fill', i: number, x: number, y: number) {
    if (!app.proj || !preset) return
    const list =
      kind === 'speaker'
        ? app.proj.venue.speakers
        : kind === 'sub'
          ? app.proj.venue.subs
          : (app.proj.venue.fills ?? [])
    const s = list[i]
    if (!s) return
    s.x = clamp(snap(x), -preset.widthM / 2, preset.widthM / 2)
    s.y = clamp(snap(y), -STAGE_DEPTH, preset.depthM)
  }

  function start(e: PointerEvent, target: Target) {
    if (dragPointerId !== null) return
    const isSide = target.kind === 'sideListener' || target.kind === 'sideSpeaker' || target.kind === 'sideFill'
    const targetSvg = isSide ? sideSvg : svg
    const captureTarget = isSide ? sideSvg : (e.currentTarget as Element)
    if (!captureTarget) return
    let shift: Point2D = { x: 0, y: 0 }
    if (activeSuggestion && targetSvg) {
      const beforePt = toWorld(targetSvg, e)
      flushSync(() => {
        app.dismissArraySuggestion('配置を変更したため、提案を破棄しました')
      })
      const afterPt = toWorld(targetSvg, e)
      shift = computeDragShift(beforePt, afterPt)
    }
    if (!captureTarget.isConnected) return
    captureTarget.setPointerCapture(e.pointerId)
    dragShift = shift
    fillDragOffset = null
    fillDragCrowded = false
    if (target.kind === 'sub' && app.proj && svg) {
      const s = app.proj.venue.subs[target.index]
      const layout = subLayouts[target.index]
      if (s) {
        const pt = applyDragShift(toWorld(svg, e), shift)
        subDragOffset = startSubDragOffset(s, pt, layout ? { x: layout.hx, y: layout.hy } : undefined)
        subDragCrowded = layout?.crowded ?? false
      } else {
        subDragOffset = null
        subDragCrowded = false
      }
    } else if (target.kind === 'fill' && app.proj?.venue.fills && svg) {
      subDragOffset = null
      subDragCrowded = false
      const f = app.proj.venue.fills[target.index]
      const layout = fillLayouts[target.index]
      if (f) {
        const pt = applyDragShift(toWorld(svg, e), shift)
        fillDragOffset = startSubDragOffset(f, pt, layout ? { x: layout.hx, y: layout.hy } : undefined)
        fillDragCrowded = layout?.crowded ?? false
      }
    } else {
      subDragOffset = null
      subDragCrowded = false
    }
    drag = target
    dragPointerId = e.pointerId
    e.preventDefault()
  }

  function moveTop(e: PointerEvent) {
    if (!drag || e.pointerId !== dragPointerId || !app.proj || !svg) return
    const { x, y } = applyDragShift(toWorld(svg, e), dragShift)
    if (drag.kind === 'listener') moveListener(x, y)
    else if (drag.kind === 'speaker') movePA('speaker', drag.index, x, y)
    else if (drag.kind === 'sub') {
      if (!app.proj.venue.subs[drag.index]) return
      if (subDragOffset) {
        if (!subDragOffset.moved && Math.hypot(x - subDragOffset.startPointerX, y - subDragOffset.startPointerY) < unit * 0.08) {
          return
        }
        subDragOffset.moved = true
        const pos = applySubDragPosition({ x, y }, subDragOffset)
        movePA('sub', drag.index, pos.x, pos.y)
      } else {
        movePA('sub', drag.index, x, y)
      }
    } else if (drag.kind === 'fill') {
      if (!app.proj.venue.fills?.[drag.index]) return
      if (fillDragOffset) {
        if (!fillDragOffset.moved && Math.hypot(x - fillDragOffset.startPointerX, y - fillDragOffset.startPointerY) < unit * 0.08) {
          return
        }
        fillDragOffset.moved = true
        const pos = applySubDragPosition({ x, y }, fillDragOffset)
        movePA('fill', drag.index, pos.x, pos.y)
      } else {
        movePA('fill', drag.index, x, y)
      }
    } else if (drag.kind === 'speakerAim') {
      const s = app.proj.venue.speakers[drag.index]
      // speaker forward is (-sin yaw, cos yaw)
      const deg = (Math.atan2(-(x - s.x), y - s.y) * 180) / Math.PI
      s.aimYawDeg = Math.round(deg / YAW_SNAP) * YAW_SNAP
    } else if (drag.kind === 'yaw') {
      const l = app.proj.listener
      const deg = (Math.atan2(x - l.x, -(y - l.y)) * 180) / Math.PI
      app.proj.listener.yawDeg = snap(deg, YAW_SNAP) % 360
    }
  }

  function moveSide(e: PointerEvent) {
    if (!drag || e.pointerId !== dragPointerId || !app.proj || !sideSvg) return
    const { x, y } = applyDragShift(toWorld(sideSvg, e), dragShift)
    const z = -y
    if (drag.kind === 'sideListener') {
      app.proj.listener.z = Number(clamp(snap(z, Z_SNAP), 0.4, sideCeil).toFixed(1))
      if (preset) app.proj.listener.y = clamp(snap(x), 0, preset.depthM)
    } else if (drag.kind === 'sideSpeaker') {
      const nextZ = Number(clamp(snap(z, SNAP), 0.5, sideCeil).toFixed(1))
      for (const idx of drag.indices) {
        const s = app.proj.venue.speakers[idx]
        if (s) s.z = nextZ
      }
    } else if (drag.kind === 'sideFill' && app.proj.venue.fills) {
      const nextZ = Number(clamp(snap(z, Z_SNAP), 0, sideCeil).toFixed(1))
      for (const idx of drag.indices) {
        const f = app.proj.venue.fills[idx]
        if (f) f.z = nextZ
      }
    }
  }

  function end(e: PointerEvent) {
    if (e.pointerId !== dragPointerId) return
    drag = null
    dragPointerId = null
    dragShift = { x: 0, y: 0 }
    subDragOffset = null
    subDragCrowded = false
    fillDragOffset = null
    fillDragCrowded = false
  }

  function key(e: KeyboardEvent, target: Target) {
    if (!app.proj) return
    if (target.kind === 'sideSpeaker') {
      const first = app.proj.venue.speakers[target.indices[0]]
      if (!first) return
      const nextZ = stepSideSpeakerZ(first.z, e.key, e.shiftKey, sideCeil, SNAP)
      if (nextZ === null) return
      e.preventDefault()
      for (const idx of target.indices) {
        const s = app.proj.venue.speakers[idx]
        if (s) s.z = nextZ
      }
      return
    }
    if (target.kind === 'sideFill' && app.proj.venue.fills) {
      const first = app.proj.venue.fills[target.indices[0]]
      if (!first) return
      const nextZ = stepFillSideZ(first.z, e.key, e.shiftKey, sideCeil, Z_SNAP)
      if (nextZ === null) return
      e.preventDefault()
      for (const idx of target.indices) {
        const f = app.proj.venue.fills[idx]
        if (f) f.z = nextZ
      }
      return
    }
    if (target.kind === 'sideListener') {
      const next = stepSideListener(app.proj.listener.y, app.proj.listener.z, e.key, e.shiftKey, preset?.depthM ?? 70, sideCeil, SNAP, Z_SNAP)
      if (!next) return
      e.preventDefault()
      app.proj.listener.y = next.y
      app.proj.listener.z = next.z
      return
    }
    if (target.kind === 'fill' && app.proj.venue.fills) {
      const f = app.proj.venue.fills[target.index]
      if (!f) return
      const next = stepFillTop(f.x, f.y, e.key, e.shiftKey, preset?.widthM ?? 80, preset?.depthM ?? 70, SNAP)
      if (!next) return
      e.preventDefault()
      f.x = next.x
      f.y = next.y
      return
    }
    const d = ({ ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] } as Record<string, number[]>)[e.key]
    if (!d) return
    e.preventDefault()
    const step = e.shiftKey ? 5 : SNAP
    if (target.kind === 'listener') {
      moveListener(app.proj.listener.x + d[0] * step, app.proj.listener.y + d[1] * step)
    } else if (target.kind === 'speaker' || target.kind === 'sub') {
      const s = target.kind === 'speaker' ? app.proj.venue.speakers[target.index] : app.proj.venue.subs[target.index]
      movePA(target.kind, target.index, s.x + d[0] * step, s.y + d[1] * step)
    } else if (target.kind === 'yaw') {
      app.proj.listener.yawDeg = (app.proj.listener.yawDeg + d[0] * (e.shiftKey ? 45 : YAW_SNAP) + 360) % 360
    } else if (target.kind === 'speakerAim') {
      const s = app.proj.venue.speakers[target.index]
      s.aimYawDeg = clamp((s.aimYawDeg ?? 0) + d[0] * YAW_SNAP, -180, 180)
    }
  }

  function spkHandle(s: project.Speaker, len: number) {
    const rad = ((s.aimYawDeg ?? 0) * Math.PI) / 180
    return { x: s.x - Math.sin(rad) * len, y: s.y + Math.cos(rad) * len }
  }

  function conePath(s: project.Speaker, len: number, widthDeg: number): string {
    const yaw = ((s.aimYawDeg ?? 0) * Math.PI) / 180
    const half = (Math.min(Math.max(widthDeg, 15), 160) * 0.5 * Math.PI) / 180
    const p1 = { x: s.x - Math.sin(yaw - half) * len, y: s.y + Math.cos(yaw - half) * len }
    const p2 = { x: s.x - Math.sin(yaw + half) * len, y: s.y + Math.cos(yaw + half) * len }
    return `M${s.x} ${s.y} L${p1.x} ${p1.y} A${len} ${len} 0 0 1 ${p2.x} ${p2.y} Z`
  }

  function sideConePath(s: project.Speaker, len: number, vertDeg: number): string {
    const tilt = ((s.aimTiltDeg ?? 0) * Math.PI) / 180
    const half = (Math.min(Math.max(vertDeg, 6), 120) * 0.5 * Math.PI) / 180
    const p1 = { x: s.y + Math.cos(tilt - half) * len, y: -(s.z + Math.sin(tilt - half) * len) }
    const p2 = { x: s.y + Math.cos(tilt + half) * len, y: -(s.z + Math.sin(tilt + half) * len) }
    return `M${s.y} ${-s.z} L${p1.x} ${p1.y} L${p2.x} ${p2.y} Z`
  }

  function effectiveVertBeamDeg(): number {
    return calcEffectiveVertBeamDeg(displayProj?.spatial)
  }

  const yawRad = $derived(((app.proj?.listener.yawDeg ?? 0) * Math.PI) / 180)
  const handle = $derived({
    x: (app.proj?.listener.x ?? 0) + Math.sin(yawRad) * unit * 5,
    y: (app.proj?.listener.y ?? 0) - Math.cos(yawRad) * unit * 5,
  })

  const where = (x: number, y: number, z?: number) =>
    z === undefined ? `x ${x.toFixed(1)} m, y ${y.toFixed(1)} m` : `x ${x.toFixed(1)} m, y ${y.toFixed(1)} m, z ${z.toFixed(1)} m`
  const elFromListener = (s: project.Speaker) => {
    if (!app.proj) return 0
    const h = Math.hypot(s.x - app.proj.listener.x, s.y - app.proj.listener.y)
    return (Math.atan2(s.z - app.proj.listener.z, h) * 180) / Math.PI
  }
</script>

<section>
  <h2>会場マップ <span class="tip">{tip || 'ドラッグで移動、PAの矢印で向き、下の側面図で高さを調整'}</span></h2>
  {#if app.proj && preset}
    {#if muteSoloActive}
      <div class="mute-banner" role="status">
        <span>{MUTE_SOLO_BANNER_TEXT}</span>
        <button type="button" class="mute-banner-btn" onclick={() => app.clearMuteAndSolo()}>解除</button>
      </div>
    {/if}
    <HeatmapControls
      mode={heatmapMode}
      onModeChange={setHeatmapMode}
      subHz={heatmapHz}
      onSubHzChange={setHeatmapHz}
      subUnavailableReason={heatmapUnavailableReason}
      subLoading={heatmapLoading}
      subError={heatmapError}
      subSeatDb={listenerRelDb}
      targetOptions={mainTargetOptions}
      {mainTargetValue}
      onMainTargetChange={setMainTargetValue}
      {mainInterfDisabled}
      {mainDiffDisabledReason}
      {mainHz}
      onMainHzChange={(hz) => (mainHz = hz)}
      {mainSignal}
      onMainSignalChange={(sig) => (mainSignal = sig)}
      {mainMetric}
      onMainMetricChange={setMainMetric}
      {mainLoading}
      {mainError}
      {mainSeatLoading}
      {mainSeatError}
      mainSeatDb={listenerMainDb}
      {mainFringeNote}
      {mainInterfNote}
      hasBaseline={activeMainBaseline !== null}
      compareDisabled={activeSuggestion !== null}
      {baselineNotice}
      onCaptureBaseline={captureBaseline}
      onClearBaseline={clearBaseline}
    />
    {#if activeSuggestion}
      <div class="suggest-banner" role="status">提案の配置を表示中(未適用)</div>
    {/if}
    <div class="box top">
      <svg
        bind:this={svg}
        viewBox={`${view.x} ${view.y} ${view.w} ${view.h}`}
        preserveAspectRatio="xMidYMid meet"
        role="group"
        aria-label="会場の上面図"
        onpointermove={moveTop}
        onpointerup={end}
        onpointercancel={end}
      >
        <rect x={-preset.widthM / 2} y={0} width={preset.widthM} height={preset.depthM} class="floor" />
        {#if activeDisplay.visible?.url}
          <image
            href={activeDisplay.visible.url}
            x={-preset.widthM / 2}
            y={0}
            width={preset.widthM}
            height={preset.depthM}
            preserveAspectRatio="none"
            class="heatmap"
            class:stale={activeDisplay.stale}
            aria-hidden="true"
          />
        {/if}
        <rect x={-stageW / 2} y={-STAGE_DEPTH} width={stageW} height={STAGE_DEPTH} class="stage" />
        <text x="0" y={-STAGE_DEPTH / 2} class="label" font-size={unit * 1.6}>STAGE</text>

        <!-- PA指向性コーン(omni 以外) -->
        {#if (displayProj?.spatial.paDirectivity ?? app.proj.spatial.paDirectivity) !== 'omni'}
          {#each (displayProj?.venue.speakers ?? app.proj.venue.speakers) as s (s.id)}
            <path d={conePath(s, Math.min(preset.depthM * 0.65, 40), (displayProj?.spatial.paHorizDeg ?? app.proj.spatial.paHorizDeg) || 90)} class="cone" />
          {/each}
        {/if}

        {#each app.proj.venue.speakers as s, i (s.id)}
          {@const aimPt = spkHandle(s, unit * PA_HANDLE_OFFSET_UNITS)}
          <line x1={s.x} y1={s.y} x2={aimPt.x} y2={aimPt.y} class="spk-aim" stroke-width={unit * 0.22} />
          <circle
            cx={aimPt.x}
            cy={aimPt.y}
            r={unit * PA_HANDLE_R_UNITS}
            class="spk-handle"
            role="slider"
            tabindex="0"
            aria-label={`スピーカー ${s.id} の向き`}
            aria-valuenow={s.aimYawDeg ?? 0}
            aria-valuemin="-180"
            aria-valuemax="180"
            onpointerdown={(e) => start(e, { kind: 'speakerAim', index: i })}
            onkeydown={(e) => key(e, { kind: 'speakerAim', index: i })}
            onpointerenter={() => (tip = `PA ${s.id} 向き: ${(s.aimYawDeg ?? 0)}°`)}
            onpointerleave={() => (tip = '')}
          />
          <g
            class="speaker"
            class:active={drag?.kind === 'speaker' && drag.index === i}
            role="slider"
            tabindex="0"
            aria-label={`スピーカー ${s.id}`}
            aria-valuetext={where(s.x, s.y, s.z)}
            aria-valuenow={s.x}
            onpointerdown={(e) => start(e, { kind: 'speaker', index: i })}
            onkeydown={(e) => key(e, { kind: 'speaker', index: i })}
            onpointerenter={() => (tip = `スピーカー ${s.id}: ${where(s.x, s.y, s.z)} (仰角 ${elFromListener(s).toFixed(1)}°)`)}
            onpointerleave={() => (tip = '')}
          >
            <rect
              x={s.x - unit * (PA_RECT_W_UNITS / 2)}
              y={s.y - unit * (PA_RECT_H_UNITS / 2)}
              width={unit * PA_RECT_W_UNITS}
              height={unit * PA_RECT_H_UNITS}
            />
            <text x={s.x} y={s.y} class="spk-label" font-size={unit * 1.5}>{s.id}</text>
          </g>
        {/each}

        <!-- サブウーファー(重なり時の引き出し線と実位置の点はつまみより背面) -->
        {#each app.proj.venue.subs as s, i (s.id)}
          {@const layout = displaySub(i)}
          {#if layout?.crowded}
            {@const inv = subPhysical && subPolarityOf(s) === 'inverted'}
            {@const off = app.proj.sub.enabled !== 'on'}
            <line
              x1={s.x}
              y1={s.y}
              x2={layout.hx}
              y2={layout.hy}
              class="sub-leader"
              class:inv
              class:off
              stroke-width={unit * 0.16}
            />
            <circle
              cx={s.x}
              cy={s.y}
              r={unit * SUB_DOT_R_UNITS}
              class="sub-dot"
              class:inv
              class:off
              stroke-width={unit * 0.14}
            />
          {/if}
        {/each}

        <!-- サブウーファー -->
        {#each app.proj.venue.subs as s, i (s.id)}
          {@const inv = subPhysical && subPolarityOf(s) === 'inverted'}
          {@const layout = displaySub(i)}
          {@const crowded = layout?.crowded ?? false}
          {@const hx = layout ? layout.hx : s.x}
          {@const hy = layout ? layout.hy : s.y}
          {@const rw = unit * (crowded ? SUB_HANDLE_W_UNITS : SUB_RECT_W_UNITS)}
          {@const rh = unit * (crowded ? SUB_HANDLE_H_UNITS : SUB_RECT_H_UNITS)}
          {@const numLabel = `${i + 1}${inv ? 'Ø' : ''}`}
          <g
            class="sub"
            class:crowded
            class:off={app.proj.sub.enabled !== 'on'}
            class:inv
            class:active={drag?.kind === 'sub' && drag.index === i}
            role="slider"
            tabindex="0"
            aria-label={`サブウーファー ${s.id}`}
            aria-valuetext={where(s.x, s.y, s.z)}
            aria-valuenow={s.x}
            onpointerdown={(e) => start(e, { kind: 'sub', index: i })}
            onkeydown={(e) => key(e, { kind: 'sub', index: i })}
            onpointerenter={() =>
              (tip = `${crowded ? `#${i + 1} ` : ''}${
                subPhysical
                  ? `サブ ${s.id}: ${where(s.x, s.y, s.z)} (${subGainOf(s).toFixed(1)} dB / ${subDelayOf(s).toFixed(1)} ms / ${inv ? '逆相' : '正相'})`
                  : `サブ ${s.id}: ${where(s.x, s.y, s.z)}`
              }`)}
            onpointerleave={() => (tip = '')}
          >
            <rect
              x={hx - rw / 2}
              y={hy - rh / 2}
              width={rw}
              height={rh}
              rx={crowded ? unit * 0.45 : undefined}
            />
            <text x={hx} y={hy} class="spk-label" font-size={unit * (crowded ? 0.95 : 1.0)}>
              {crowded ? numLabel : inv ? 'SUBØ' : 'SUB'}
            </text>
          </g>
        {/each}

        <!-- 補助スピーカー: 重なり時の引き出し線と実位置の点 -->
        {#each app.proj.venue.fills ?? [] as f, i (f.id)}
          {@const layout = displayFill(i)}
          {#if layout?.crowded}
            {@const off = !isFillAudible(app.proj.venue, f)}
            <line
              x1={f.x}
              y1={f.y}
              x2={layout.hx}
              y2={layout.hy}
              class="fill-leader"
              class:off
              stroke-width={unit * 0.14}
            />
            <circle
              cx={f.x}
              cy={f.y}
              r={unit * FILL_DOT_R_UNITS}
              class="fill-dot"
              class:off
              stroke-width={unit * 0.12}
            />
          {/if}
        {/each}

        <!-- 補助スピーカー: 紫の台形でPA・サブと区別 -->
        {#each app.proj.venue.fills ?? [] as f, i (f.id)}
          {@const layout = displayFill(i)}
          {@const crowded = layout?.crowded ?? false}
          {@const hx = layout ? layout.hx : f.x}
          {@const hy = layout ? layout.hy : f.y}
          {@const hw = unit * (FILL_SHAPE_W_UNITS / 2)}
          {@const hh = unit * (FILL_SHAPE_H_UNITS / 2)}
          {@const off = !isFillAudible(app.proj.venue, f)}
          <g
            class="fill-spk"
            class:crowded
            class:off
            class:active={drag?.kind === 'fill' && drag.index === i}
            role="slider"
            tabindex="0"
            aria-label={`${fillKindLabel(f)} ${f.id}`}
            aria-valuetext={where(f.x, f.y, f.z)}
            aria-valuenow={f.x}
            onpointerdown={(e) => start(e, { kind: 'fill', index: i })}
            onkeydown={(e) => key(e, { kind: 'fill', index: i })}
            onpointerenter={() =>
              (tip = `${fillKindLabel(f)} ${f.id}: ${where(f.x, f.y, f.z)} (${f.gainDb >= 0 ? '+' : ''}${f.gainDb.toFixed(1)} dB / ${f.delayMs.toFixed(1)} ms${f.muted ? ' / ミュート' : ''})`)}
            onpointerleave={() => (tip = '')}
          >
            <polygon
              points={`${hx - hw * 0.72},${hy - hh} ${hx + hw * 0.72},${hy - hh} ${hx + hw},${hy + hh} ${hx - hw},${hy + hh}`}
            />
            <text x={hx} y={hy + hh * 0.08} class="spk-label" font-size={unit * (crowded ? 0.85 : 0.9)}>
              {crowded && fillKindOf(f) === 'front' ? i + 1 : f.id}
            </text>
          </g>
        {/each}

        <!-- 向きのつまみ -->
        <line x1={app.proj.listener.x} y1={app.proj.listener.y} x2={handle.x} y2={handle.y} class="aim" stroke-width={unit * 0.25} />
        <circle
          cx={handle.x}
          cy={handle.y}
          r={unit * 1.1}
          class="yaw"
          class:active={drag?.kind === 'yaw'}
          role="slider"
          tabindex="0"
          aria-label="リスナーの向き"
          aria-valuenow={app.proj.listener.yawDeg}
          aria-valuemin="0"
          aria-valuemax="360"
          onpointerdown={(e) => start(e, { kind: 'yaw' })}
          onkeydown={(e) => key(e, { kind: 'yaw' })}
          onpointerenter={() => (tip = `向き ${app.proj?.listener.yawDeg}°`)}
          onpointerleave={() => (tip = '')}
        />

        <g
          class="listener"
          class:active={drag?.kind === 'listener'}
          transform={`translate(${app.proj.listener.x} ${app.proj.listener.y}) rotate(${app.proj.listener.yawDeg})`}
          role="slider"
          tabindex="0"
          aria-label="座席(リスナー)"
          aria-valuetext={where(app.proj.listener.x, app.proj.listener.y, app.proj.listener.z)}
          aria-valuenow={app.proj.listener.x}
          onpointerdown={(e) => start(e, { kind: 'listener' })}
          onkeydown={(e) => key(e, { kind: 'listener' })}
          onpointerenter={() =>
            (tip =
              activeSeatDb !== null
                ? `座席: ${where(app.proj!.listener.x, app.proj!.listener.y, app.proj!.listener.z)} (${formatRelativeDb(activeSeatDb)})`
                : `座席: ${where(app.proj!.listener.x, app.proj!.listener.y, app.proj!.listener.z)}`)}
          onpointerleave={() => (tip = '')}
        >
          <circle r={unit * 1.6} class="hit" />
          <circle r={unit * 1.3} />
          <path d={`M0 ${-unit * 2.6} L${unit} ${-unit * 1.2} L${-unit} ${-unit * 1.2} Z`} />
        </g>
      </svg>
    </div>

    <div class="side-wrap" class:detailed={paDetailed}>
      <div class="side-title">
        <span>側面図(高さ・仰角・{app.proj.reverb.ceilingHeightM > 0 ? `天井 ${app.proj.reverb.ceilingHeightM} m` : '野外'})</span>
        {#if paDetailed}
          <span class="side-note">扇形は目安{#if paDetailedSingleHorn}（1本のときはホーン相当）{/if}</span>
        {/if}
      </div>
      <div class="side-row">
        <div class="box side">
          <svg
            bind:this={sideSvg}
            viewBox={`${sideView.x} ${sideView.y} ${sideView.w} ${sideView.h}`}
            preserveAspectRatio="xMidYMid meet"
            role="group"
            aria-label="会場の側面図"
            onpointermove={moveSide}
            onpointerup={end}
            onpointercancel={end}
            onlostpointercapture={end}
          >
            <!-- 床と天井 -->
            <line x1={-STAGE_DEPTH} y1={0} x2={preset.depthM} y2={0} class="side-floor" stroke-width={sideUnit * 0.25} />
            <rect x={-STAGE_DEPTH} y={-1} width={STAGE_DEPTH} height={1} class="stage" />
            {#if app.proj.reverb.ceilingHeightM > 0}
              <line x1={-STAGE_DEPTH} y1={-app.proj.reverb.ceilingHeightM} x2={preset.depthM} y2={-app.proj.reverb.ceilingHeightM} class="side-ceiling" stroke-width={sideUnit * 0.2} stroke-dasharray={`${sideUnit} ${sideUnit * 0.6}`} />
            {/if}

            <!-- PA 垂直指向性コーン(詳細時は目安表示) + 直達視線 -->
            {#each (displayProj?.venue.speakers ?? app.proj.venue.speakers) as s (s.id)}
              {#if (displayProj?.spatial.paDirectivity ?? app.proj.spatial.paDirectivity) !== 'omni'}
                <path
                  d={sideConePath(s, preset.depthM * 0.85, effectiveVertBeamDeg())}
                  class="side-cone"
                  class:guide={paDetailed}
                  stroke-dasharray={paDetailed ? `${sideUnit * 0.7} ${sideUnit * 0.5}` : undefined}
                />
              {/if}
              <line x1={s.y} y1={-s.z} x2={app.proj.listener.y} y2={-app.proj.listener.z} class="sight" stroke-width={sideUnit * 0.14} stroke-dasharray={`${sideUnit * 0.5} ${sideUnit * 0.5}`} />
            {/each}

            <!-- ラインアレイ(詳細)の実スケール素子配置 + 選択中1台の耳の高さ面への向き線 -->
            {#if paDetailed}
              {#if focusedDetail && !focusedDetail.geom.isSingleHorn}
                <g class="la-ear-rays" aria-hidden="true">
                  {#each focusedDetail.geom.elements as el (el.index)}
                    {@const hit = intersectRayWithEarPlane(el.world, el.fwd, app.proj.listener.z, preset.depthM, sideView.x + sideView.w, sideView.x)}
                    <line
                      x1={el.world.y}
                      y1={-el.world.z}
                      x2={hit.endY}
                      y2={-hit.endZ}
                      class={hit.hitInAudience ? 'la-ear-ray' : 'la-ear-ray faint'}
                      stroke-width={sideUnit * (hit.hitInAudience ? 0.12 : 0.08)}
                    />
                    {#if hit.hitInAudience && hit.hitY !== null}
                      <circle
                        cx={hit.hitY}
                        cy={-app.proj.listener.z}
                        r={sideUnit * 0.24}
                        class="la-ear-dot"
                      />
                    {/if}
                  {/each}
                </g>
              {/if}
              {#each detailedGeometries as d (d.speaker.id)}
                <g class="la-world" aria-hidden="true">
                  {#if d.geom.arcCurve.length > 1}
                    <polyline
                      points={polylinePointsAttr(d.geom.arcCurve)}
                      class="la-arc"
                      stroke-width={sideUnit * 0.18}
                    />
                  {/if}
                  {#each d.geom.elements as el (el.index)}
                    <line
                      x1={el.world.y}
                      y1={-el.world.z}
                      x2={el.world.y + el.fwd.y * sideUnit * 0.95}
                      y2={-(el.world.z + el.fwd.z * sideUnit * 0.95)}
                      class="la-ray"
                      stroke-width={sideUnit * 0.1}
                    />
                    <circle
                      cx={el.world.y}
                      cy={-el.world.z}
                      r={sideUnit * 0.24}
                      class="la-dot"
                      stroke-width={sideUnit * 0.06}
                    />
                  {/each}
                </g>
              {/each}
            {/if}

            <!-- PA つまみ(奥行きと高さが重なる左右はまとめて動かす) -->
            {#each sideSpeakerGroups as g (g.key)}
              {@const single = g.speakers.length === 1 ? g.speakers[0] : null}
              <g
                class="speaker"
                role="slider"
                tabindex="0"
                aria-label={`スピーカー ${g.names} の高さ`}
                aria-valuenow={g.z}
                aria-valuemin="0.5"
                aria-valuemax={sideCeil}
                aria-valuetext={`${g.z.toFixed(1)} m`}
                onpointerdown={(e) => {
                  selectFocusedFromGroup(g.speakers)
                  start(e, { kind: 'sideSpeaker', indices: g.indices })
                }}
                onkeydown={(e) => key(e, { kind: 'sideSpeaker', indices: g.indices })}
                onfocus={() => selectFocusedFromGroup(g.speakers)}
                onpointerenter={() => {
                  selectFocusedFromGroup(g.speakers)
                  tip = single
                    ? `${single.id} 高さ ${single.z.toFixed(1)} m / 仰俯角 ${(single.aimTiltDeg ?? 0)}° / 仰角 ${elFromListener(single).toFixed(1)}°`
                    : `${g.names} 高さ ${g.z.toFixed(1)} m(重なっているため一緒に移動)`
                }}
                onpointerleave={() => (tip = '')}
              >
                <circle
                  cx={g.y}
                  cy={-g.z}
                  r={sideUnit * 1.1}
                  class="side-spk"
                  class:detailed={paDetailed}
                />
                <text x={g.y} y={-g.z - sideUnit * 1.8} class="side-label" font-size={sideUnit * 1.4}>{g.label}</text>
              </g>
            {/each}

            <!-- 補助スピーカー 側面図つまみ(メインPAと重なるときはステージ側へずらして描く) -->
            {#each sideFillGroups as g (g.key)}
              {@const allOff = g.fills.every((f) => !isFillAudible(app.proj!.venue, f))}
              {@const dr = sideUnit * 0.95}
              {@const gy = sideFillDisplayY(g.y, g.z, app.proj.venue.speakers, sideUnit)}
              <g
                class="fill-spk"
                class:off={allOff}
                role="slider"
                tabindex="0"
                aria-label={`${fillKindLabel(g.fills[0])} ${g.names} の高さ`}
                aria-valuenow={g.z}
                aria-valuemin="0"
                aria-valuemax={sideCeil}
                aria-valuetext={`${g.z.toFixed(1)} m`}
                onpointerdown={(e) => start(e, { kind: 'sideFill', indices: g.indices })}
                onkeydown={(e) => key(e, { kind: 'sideFill', indices: g.indices })}
                onpointerenter={() =>
                  (tip = g.fills.length === 1
                    ? `${fillKindLabel(g.fills[0])} ${g.fills[0].id} 高さ ${g.z.toFixed(1)} m`
                    : `${fillKindLabel(g.fills[0])} ${g.names} 高さ ${g.z.toFixed(1)} m(重なっているため一緒に移動)`)}
                onpointerleave={() => (tip = '')}
              >
                {#if gy !== g.y}
                  <line x1={gy} y1={-g.z} x2={g.y} y2={-g.z} class="fill-leader" stroke-width={sideUnit * 0.14} />
                {/if}
                <polygon
                  points={`${gy},${-g.z - dr} ${gy + dr},${-g.z} ${gy},${-g.z + dr} ${gy - dr},${-g.z}`}
                  class="side-fill"
                />
                <text x={gy} y={-g.z + dr + sideUnit * 1.4} class="side-fill-label" font-size={sideUnit * 1.2}>
                  {g.label}
                </text>
              </g>
            {/each}

            <!-- リスナー耳の高さ -->
            <g
              class="listener"
              role="slider"
              tabindex="0"
              aria-label="リスナー耳の高さ"
              aria-valuenow={app.proj.listener.z}
              aria-valuemin="0.4"
              aria-valuemax={sideCeil}
              aria-valuetext={`y ${app.proj.listener.y.toFixed(1)} m, z ${app.proj.listener.z.toFixed(1)} m`}
              onpointerdown={(e) => start(e, { kind: 'sideListener' })}
              onkeydown={(e) => key(e, { kind: 'sideListener' })}
              onpointerenter={() => (tip = `耳の高さ ${app.proj!.listener.z.toFixed(1)} m (y ${app.proj!.listener.y.toFixed(1)} m)`)}
              onpointerleave={() => (tip = '')}
            >
              <circle cx={app.proj.listener.y} cy={-app.proj.listener.z} r={sideUnit * 1.0} />
              <line x1={app.proj.listener.y} y1={-app.proj.listener.z} x2={app.proj.listener.y} y2={0} stroke="var(--warn)" stroke-width={sideUnit * 0.25} />
              <text x={app.proj.listener.y} y={-app.proj.listener.z - sideUnit * 1.8} class="side-label" font-size={sideUnit * 1.3}>耳 {app.proj.listener.z.toFixed(1)}m</text>
            </g>
          </svg>
        </div>

        {#if paDetailed && focusedDetail}
          {@const d = focusedDetail}
          {@const vb = d.layout.viewBox}
          {@const u = d.layout.unit}
          {@const yawDeg = d.speaker.aimYawDeg ?? 0}
          {@const tiltDeg = d.speaker.aimTiltDeg ?? 0}
          <div class="side-inset">
            <div class="inset-head">
              <span class="inset-title">素子拡大</span>
              {#if detailedGeometries.length > 1}
                <div class="inset-tabs" role="group" aria-label="拡大表示するスピーカー">
                  {#each detailedGeometries as item (item.speaker.id)}
                    <button
                      type="button"
                      class="inset-tab"
                      class:active={item.speaker.id === d.speaker.id}
                      aria-pressed={item.speaker.id === d.speaker.id}
                      onclick={() => (focusedSideSpeakerId = item.speaker.id)}
                    >
                      {item.speaker.id}
                    </button>
                  {/each}
                </div>
              {:else}
                <span class="inset-id">{d.speaker.id}</span>
              {/if}
            </div>
            <div class="box inset-box">
              <svg
                viewBox={`${vb.x} ${vb.y} ${vb.w} ${vb.h}`}
                preserveAspectRatio="xMidYMid meet"
                role="img"
                aria-label={`スピーカー ${d.speaker.id} のラインアレイ素子側面拡大図`}
              >
                <!-- 原点(弧中央)のクロスヘア -->
                <line x1={vb.x} y1={-d.speaker.z} x2={vb.x + vb.w} y2={-d.speaker.z} class="inset-axis" stroke-width={u * 0.1} />
                <line x1={d.speaker.y} y1={vb.y} x2={d.speaker.y} y2={vb.y + vb.h} class="inset-axis" stroke-width={u * 0.1} />

                <!-- 基準円弧(または直線) -->
                {#if d.geom.arcCurve.length > 1}
                  <polyline
                    points={polylinePointsAttr(d.geom.arcCurve)}
                    class="inset-arc"
                    stroke-width={u * 0.18}
                    stroke-dasharray={d.geom.isStraight ? undefined : `${u * 0.55} ${u * 0.35}`}
                  />
                {/if}

                <!-- 各素子の向き線・筐体・中心点 -->
                {#each d.geom.elements as el (el.index)}
                  {@const quad = elementSideQuad(el.world, el.fwd, el.tangent, d.layout.boxDepthM, d.layout.boxHeightM)}
                  <line
                    x1={el.world.y}
                    y1={-el.world.z}
                    x2={el.world.y + el.fwd.y * d.layout.rayLenM}
                    y2={-(el.world.z + el.fwd.z * d.layout.rayLenM)}
                    class="inset-ray"
                    stroke-width={u * 0.16}
                  />
                  <polygon
                    points={polygonPointsAttr(quad)}
                    class="inset-el"
                    stroke-width={u * 0.16}
                  />
                  <circle cx={el.world.y} cy={-el.world.z} r={u * 0.22} class="inset-dot" />
                {/each}

                <!-- 弧中央(基準点) -->
                <circle cx={d.speaker.y} cy={-d.speaker.z} r={u * 0.34} class="inset-origin" stroke-width={u * 0.16} />
              </svg>
              <span class="axis-tag top" aria-hidden="true">↑ +z</span>
              <span class="axis-tag right" aria-hidden="true">+y →</span>
            </div>
            <div
              class="inset-meta"
              title={`${d.speaker.id}: ${d.geom.isSingleHorn ? '1本（ホーン相当）' : `${d.geom.elementCount}本 / 全長 ${d.geom.lengthM.toFixed(1)}m / 開き角 ${d.geom.splayDeg.toFixed(0)}° / 集中 ${d.geom.curve.toFixed(1)}`} / 水平 ${yawDeg}° / 傾き ${tiltDeg}° / ${formatReachText(d.geom, app.proj.listener.z, preset.depthM)}`}
            >
              <span>
                {#if d.geom.isSingleHorn}
                  1本（ホーン相当）
                {:else}
                  {d.geom.elementCount}本 / {d.geom.lengthM.toFixed(1)}m / {d.geom.splayDeg.toFixed(0)}° / 集中 {d.geom.curve.toFixed(1)}
                {/if}
              </span>
              {#if !d.geom.isSingleHorn}
                {@const reach = formatReachLines(d.geom, app.proj.listener.z, preset.depthM)}
                <span class="inset-reach">
                  <span>{reach.top}</span>
                  <span>{reach.bottom}</span>
                </span>
              {/if}
              <span>水平 {yawDeg}° 傾き {tiltDeg}°</span>
            </div>
          </div>
        {/if}
      </div>
    </div>
  {/if}
</section>

<style>
  section { display: flex; flex-direction: column; flex: 1 0 auto; min-height: 0; gap: 6px; }
  h2 { flex-shrink: 0; }
  .tip { font-weight: 400; margin-left: 10px; letter-spacing: 0; }
  .box { position: relative; min-height: 0; }
  .top { flex: 1 0 240px; min-height: 240px; }
  .side-wrap { display: flex; flex-direction: column; flex-shrink: 0; gap: 2px; height: 120px; border-top: 1px solid var(--line); padding-top: 4px; min-width: 0; }
  .side-wrap.detailed { height: 204px; }
  .side-title { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 2px 8px; font-size: 11px; color: var(--muted); }
  .side-note { font-size: 10px; color: var(--muted); opacity: 0.9; white-space: nowrap; }
  .side-row { display: flex; gap: 6px; flex: 1; min-height: 0; min-width: 0; }
  .side { flex: 1; min-width: 0; background: var(--panel-2); border: 1px solid var(--line); border-radius: 4px; }
  .side-inset { flex: 0 0 clamp(148px, 30%, 200px); min-width: 0; display: flex; flex-direction: column; gap: 2px; }
  .inset-head { display: flex; align-items: center; justify-content: space-between; gap: 4px; font-size: 10px; color: var(--muted); min-width: 0; }
  .inset-title { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .inset-id { font-weight: 600; color: var(--text); }
  .inset-tabs { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 2px; flex-shrink: 0; }
  .inset-tab { padding: 0 5px; font-size: 10px; line-height: 1.4; border-radius: 3px; border: 1px solid var(--line); background: var(--panel-2); color: var(--muted); cursor: pointer; }
  .inset-tab.active { color: var(--text); border-color: var(--accent); background: var(--accent-dim); }
  .inset-box { flex: 1; min-height: 0; background: var(--panel-2); border: 1px solid var(--line); border-radius: 4px; overflow: hidden; }
  .axis-tag { position: absolute; font-size: 9px; line-height: 1; color: var(--muted); opacity: 0.85; pointer-events: none; }
  .axis-tag.top { top: 3px; left: 4px; }
  .axis-tag.right { bottom: 3px; right: 4px; }
  .inset-meta { display: flex; flex-direction: column; align-items: center; gap: 1px; font-size: 10px; line-height: 1.25; color: var(--muted); font-variant-numeric: tabular-nums; text-align: center; }
  .inset-meta span { max-width: 100%; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .inset-meta .inset-reach { display: flex; flex-direction: column; align-items: center; font-size: 9px; color: var(--text); opacity: 0.9; white-space: normal; overflow: visible; text-overflow: clip; line-height: 1.25; }
  .inset-meta .inset-reach span { white-space: normal; overflow: visible; text-overflow: clip; overflow-wrap: anywhere; }
  .suggest-banner { flex-shrink: 0; font-size: 11px; font-weight: 600; color: var(--warn); background: var(--panel-2); border: 1px solid var(--warn); border-radius: 4px; padding: 3px 8px; text-align: center; }
  .mute-banner { flex-shrink: 0; display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 4px 8px; font-size: 11px; font-weight: 600; color: var(--warn); background: color-mix(in srgb, var(--warn) 12%, var(--panel-2)); border: 1px solid var(--warn); border-radius: 4px; padding: 4px 8px; min-width: 0; }
  .mute-banner span { min-width: 0; overflow-wrap: anywhere; }
  .mute-banner-btn { padding: 1px 8px; font-size: 11px; border-color: var(--warn); color: var(--text); flex-shrink: 0; }
  .la-ear-rays { pointer-events: none; }
  .la-ear-ray { stroke: var(--warn); stroke-opacity: 0.55; }
  .la-ear-ray.faint { stroke: var(--muted); stroke-opacity: 0.35; }
  .la-ear-dot { fill: var(--warn); fill-opacity: 0.9; }
  svg { position: absolute; inset: 0; width: 100%; height: 100%; touch-action: none; }
  .floor { fill: var(--panel-2); stroke: var(--line); stroke-width: 0.3; }
  .heatmap { pointer-events: none; transition: opacity 120ms ease; }
  .heatmap.stale { opacity: 0.35; }
  .stage { fill: #3a3f4d; stroke: var(--muted); stroke-width: 0.2; }
  .label { fill: var(--muted); text-anchor: middle; dominant-baseline: middle; pointer-events: none; }
  .cone { fill: #6ea8fe18; stroke: #6ea8fe55; stroke-width: 0.15; pointer-events: none; }
  .side-cone { fill: #6ea8fe22; stroke: #6ea8fe55; stroke-width: 0.12; pointer-events: none; }
  .side-cone.guide { fill: #6ea8fe12; stroke: #6ea8fe50; }
  .la-world { pointer-events: none; }
  .la-arc { fill: none; stroke: var(--accent); stroke-opacity: 0.85; }
  .la-ray { stroke: var(--warn); stroke-opacity: 0.85; }
  .la-dot { fill: var(--accent); stroke: var(--bg); }
  .inset-axis { stroke: var(--line); stroke-opacity: 0.8; pointer-events: none; }
  .inset-arc { fill: none; stroke: var(--muted); stroke-opacity: 0.7; pointer-events: none; }
  .inset-ray { stroke: var(--warn); stroke-opacity: 0.85; pointer-events: none; }
  .inset-el { fill: var(--accent-dim); stroke: var(--accent); pointer-events: none; }
  .inset-dot { fill: var(--text); pointer-events: none; }
  .inset-origin { fill: none; stroke: var(--warn); stroke-opacity: 0.9; pointer-events: none; }
  .sight { stroke: var(--warn); opacity: 0.45; pointer-events: none; }
  .side-floor { stroke: var(--line); }
  .side-ceiling { stroke: var(--muted); }
  .side-spk { fill: var(--accent-dim); stroke: var(--accent); stroke-width: 0.2; cursor: ns-resize; }
  .side-spk.detailed { fill: transparent; pointer-events: all; stroke-opacity: 0.75; }
  .side-label { fill: var(--muted); text-anchor: middle; pointer-events: none; }
  .speaker { cursor: grab; }
  .speaker rect { fill: var(--accent-dim); stroke: var(--accent); stroke-width: 0.25; }
  .spk-label { fill: var(--text); text-anchor: middle; dominant-baseline: middle; pointer-events: none; }
  .spk-aim { stroke: var(--accent); opacity: 0.65; pointer-events: none; }
  .spk-handle { fill: var(--bg); stroke: var(--accent); stroke-width: 0.25; cursor: grab; }
  .sub { cursor: grab; }
  .sub rect { fill: #55c58a33; stroke: var(--ok); stroke-width: 0.25; }
  .sub.inv rect { fill: #f0b24a33; stroke: var(--warn); stroke-dasharray: 0.7 0.4; }
  .sub.crowded rect { fill: color-mix(in srgb, var(--panel) 84%, var(--ok)); }
  .sub.crowded.inv rect { fill: color-mix(in srgb, var(--panel) 82%, var(--warn)); }
  .sub.crowded .spk-label { font-weight: 600; }
  .sub.off { opacity: 0.35; }
  .sub-leader { stroke: var(--ok); stroke-opacity: 0.7; pointer-events: none; }
  .sub-leader.inv { stroke: var(--warn); }
  .sub-leader.off { opacity: 0.35; }
  .sub-dot { fill: var(--ok); stroke: var(--bg); pointer-events: none; }
  .sub-dot.inv { fill: var(--warn); }
  .sub-dot.off { opacity: 0.35; }
  .fill-spk { cursor: grab; }
  .fill-spk polygon { fill: #c084fc3d; stroke: #c084fc; stroke-width: 0.24; }
  .fill-spk.crowded polygon { fill: color-mix(in srgb, var(--panel) 78%, #c084fc); }
  .fill-spk.off { opacity: 0.35; }
  .fill-leader { stroke: #c084fc; stroke-opacity: 0.72; pointer-events: none; }
  .fill-leader.off { opacity: 0.35; }
  .fill-dot { fill: #c084fc; stroke: var(--bg); pointer-events: none; }
  .fill-dot.off { opacity: 0.35; }
  .side-fill { fill: #c084fc4d; stroke: #c084fc; stroke-width: 0.2; cursor: ns-resize; }
  .side-fill-label { fill: #d8b4fe; text-anchor: middle; pointer-events: none; }
  .listener { cursor: grab; fill: var(--warn); }
  .listener .hit { fill: transparent; }
  .aim { stroke: var(--warn); opacity: 0.5; pointer-events: none; }
  .yaw { fill: var(--bg); stroke: var(--warn); stroke-width: 0.3; cursor: grab; }
  .active, .active rect, .active polygon { cursor: grabbing; }
  .speaker:focus-visible rect, .speaker:focus-visible circle, .sub:focus-visible rect, .fill-spk:focus-visible polygon, .yaw:focus-visible, .spk-handle:focus-visible, .listener:focus-visible .hit, .listener:focus-visible circle { stroke: var(--text); stroke-width: 0.4; outline: none; }
  .listener:focus-visible .hit { fill: #ffffff22; }
</style>
