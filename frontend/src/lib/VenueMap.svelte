<script lang="ts">
  import { app } from './store.svelte'
  import { clamp } from './format'
  import { groupSideSpeakers, stepSideListener, stepSideSpeakerZ } from './sideView'
  import type { project } from '../../wailsjs/go/models'

  // 上から見た会場 + 下部に側面図(高さ・仰角・PA仰俯角)。
  // 座標系: ステージ中央が原点、x は右、y は客席側(下)、z は床からの高さ(m)。
  // Speaker.aimYawDeg = 0 で客席側(+y)、正で上から見て右回り(Listener.yawDeg と同じ回転方向)。
  const preset = $derived(app.venues.find((v) => v.id === app.proj?.venue.preset))

  const STAGE_DEPTH = 6
  const SNAP = 0.5
  const Z_SNAP = 0.1
  const YAW_SNAP = 5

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
    const lisMax = (app.proj?.listener.z ?? 1.2) + 2
    return Math.max(ceil > 0 ? ceil + 2 : 0, spkMax, lisMax, 8)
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
    | { kind: 'yaw' }
    | { kind: 'sideListener' }
    | { kind: 'sideSpeaker'; indices: number[] }
  let drag = $state<Target | null>(null)
  let dragPointerId: number | null = null
  let tip = $state('')
  const sideCeil = $derived(app.proj && app.proj.reverb.ceilingHeightM > 0 ? app.proj.reverb.ceilingHeightM : 40)
  const sideSpeakerGroups = $derived(app.proj ? groupSideSpeakers(app.proj.venue.speakers) : [])

  function toWorld(el: SVGSVGElement, e: PointerEvent): { x: number; y: number } {
    const pt = el.createSVGPoint()
    pt.x = e.clientX
    pt.y = e.clientY
    const p = pt.matrixTransform(el.getScreenCTM()!.inverse())
    return { x: p.x, y: p.y }
  }

  function moveListener(x: number, y: number) {
    if (!app.proj || !preset) return
    app.proj.listener.x = clamp(snap(x), -preset.widthM / 2, preset.widthM / 2)
    app.proj.listener.y = clamp(snap(y), 0, preset.depthM)
  }

  function movePA(kind: 'speaker' | 'sub', i: number, x: number, y: number) {
    if (!app.proj || !preset) return
    const s = kind === 'speaker' ? app.proj.venue.speakers[i] : app.proj.venue.subs[i]
    s.x = clamp(snap(x), -preset.widthM / 2, preset.widthM / 2)
    s.y = clamp(snap(y), -STAGE_DEPTH, preset.depthM)
  }

  function start(e: PointerEvent, target: Target) {
    if (dragPointerId !== null) return
    const isSide = target.kind === 'sideListener' || target.kind === 'sideSpeaker'
    const captureTarget = isSide ? sideSvg : (e.currentTarget as Element)
    if (!captureTarget) return
    captureTarget.setPointerCapture(e.pointerId)
    drag = target
    dragPointerId = e.pointerId
    e.preventDefault()
  }

  function moveTop(e: PointerEvent) {
    if (!drag || e.pointerId !== dragPointerId || !app.proj || !svg) return
    const { x, y } = toWorld(svg, e)
    if (drag.kind === 'listener') moveListener(x, y)
    else if (drag.kind === 'speaker' || drag.kind === 'sub') movePA(drag.kind, drag.index, x, y)
    else if (drag.kind === 'speakerAim') {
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
    const { x, y } = toWorld(sideSvg, e)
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
    }
  }

  function end(e: PointerEvent) {
    if (e.pointerId !== dragPointerId) return
    drag = null
    dragPointerId = null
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
    if (target.kind === 'sideListener') {
      const next = stepSideListener(app.proj.listener.y, app.proj.listener.z, e.key, e.shiftKey, preset?.depthM ?? 70, sideCeil, SNAP, Z_SNAP)
      if (!next) return
      e.preventDefault()
      app.proj.listener.y = next.y
      app.proj.listener.z = next.z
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
    if (!app.proj) return 60
    const sp = app.proj.spatial
    if (sp.paDirectivity === 'omni') return 120
    if (sp.paDirectivity === 'line-array' && sp.arrayElements > 1) {
      // 視覚表示用の実効垂直ビーム幅(スプレイ角 + 素子数で絞られた主ローブ)
      return clamp(Math.max(8, (sp.arraySplayDeg || 0) + 60 / Math.max(sp.arrayElements, 1)), 8, 90)
    }
    return sp.paVertDeg || 60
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
        <rect x={-stageW / 2} y={-STAGE_DEPTH} width={stageW} height={STAGE_DEPTH} class="stage" />
        <text x="0" y={-STAGE_DEPTH / 2} class="label" font-size={unit * 1.6}>STAGE</text>

        <!-- PA指向性コーン(omni 以外) -->
        {#if app.proj.spatial.paDirectivity !== 'omni'}
          {#each app.proj.venue.speakers as s (s.id)}
            <path d={conePath(s, Math.min(preset.depthM * 0.65, 40), app.proj.spatial.paHorizDeg || 90)} class="cone" />
          {/each}
        {/if}

        {#each app.proj.venue.speakers as s, i (s.id)}
          {@const aimPt = spkHandle(s, unit * 5)}
          <line x1={s.x} y1={s.y} x2={aimPt.x} y2={aimPt.y} class="spk-aim" stroke-width={unit * 0.22} />
          <circle
            cx={aimPt.x}
            cy={aimPt.y}
            r={unit * 0.85}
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
            <rect x={s.x - unit * 1.2} y={s.y - unit * 1.6} width={unit * 2.4} height={unit * 3.2} />
            <text x={s.x} y={s.y} class="spk-label" font-size={unit * 1.5}>{s.id}</text>
          </g>
        {/each}

        <!-- サブウーファー -->
        {#each app.proj.venue.subs as s, i (s.id)}
          <g
            class="sub"
            class:off={app.proj.sub.enabled !== 'on'}
            class:active={drag?.kind === 'sub' && drag.index === i}
            role="slider"
            tabindex="0"
            aria-label={`サブウーファー ${s.id}`}
            aria-valuetext={where(s.x, s.y, s.z)}
            aria-valuenow={s.x}
            onpointerdown={(e) => start(e, { kind: 'sub', index: i })}
            onkeydown={(e) => key(e, { kind: 'sub', index: i })}
            onpointerenter={() => (tip = `サブ ${s.id}: ${where(s.x, s.y, s.z)}`)}
            onpointerleave={() => (tip = '')}
          >
            <rect x={s.x - unit * 1.4} y={s.y - unit * 1.1} width={unit * 2.8} height={unit * 2.2} />
            <text x={s.x} y={s.y} class="spk-label" font-size={unit * 1.1}>SUB</text>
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
          onpointerenter={() => (tip = `座席: ${where(app.proj!.listener.x, app.proj!.listener.y, app.proj!.listener.z)}`)}
          onpointerleave={() => (tip = '')}
        >
          <circle r={unit * 1.6} class="hit" />
          <circle r={unit * 1.3} />
          <path d={`M0 ${-unit * 2.6} L${unit} ${-unit * 1.2} L${-unit} ${-unit * 1.2} Z`} />
        </g>
      </svg>
    </div>

    <div class="side-wrap">
      <div class="side-title">側面図(高さ・仰角・{app.proj.reverb.ceilingHeightM > 0 ? `天井 ${app.proj.reverb.ceilingHeightM} m` : '野外'})</div>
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

          <!-- PA 垂直指向性コーン + 直達視線 -->
          {#each app.proj.venue.speakers as s (s.id)}
            {#if app.proj.spatial.paDirectivity !== 'omni'}
              <path d={sideConePath(s, preset.depthM * 0.85, effectiveVertBeamDeg())} class="side-cone" />
            {/if}
            <line x1={s.y} y1={-s.z} x2={app.proj.listener.y} y2={-app.proj.listener.z} class="sight" stroke-width={sideUnit * 0.14} stroke-dasharray={`${sideUnit * 0.5} ${sideUnit * 0.5}`} />
          {/each}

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
              onpointerdown={(e) => start(e, { kind: 'sideSpeaker', indices: g.indices })}
              onkeydown={(e) => key(e, { kind: 'sideSpeaker', indices: g.indices })}
              onpointerenter={() =>
                (tip = single
                  ? `${single.id} 高さ ${single.z.toFixed(1)} m / 仰俯角 ${(single.aimTiltDeg ?? 0)}° / 仰角 ${elFromListener(single).toFixed(1)}°`
                  : `${g.names} 高さ ${g.z.toFixed(1)} m(重なっているため一緒に移動)`)}
              onpointerleave={() => (tip = '')}
            >
              <circle cx={g.y} cy={-g.z} r={sideUnit * 1.1} class="side-spk" />
              <text x={g.y} y={-g.z - sideUnit * 1.8} class="side-label" font-size={sideUnit * 1.4}>{g.label}</text>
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
    </div>
  {/if}
</section>

<style>
  section { display: flex; flex-direction: column; height: 100%; min-height: 0; gap: 6px; }
  .tip { font-weight: 400; margin-left: 10px; letter-spacing: 0; }
  .box { position: relative; min-height: 0; }
  .top { flex: 1; }
  .side-wrap { display: flex; flex-direction: column; gap: 2px; height: 120px; border-top: 1px solid var(--line); padding-top: 4px; }
  .side-title { font-size: 11px; color: var(--muted); }
  .side { flex: 1; background: var(--panel-2); border: 1px solid var(--line); border-radius: 4px; }
  svg { position: absolute; inset: 0; width: 100%; height: 100%; touch-action: none; }
  .floor { fill: var(--panel-2); stroke: var(--line); stroke-width: 0.3; }
  .stage { fill: #3a3f4d; stroke: var(--muted); stroke-width: 0.2; }
  .label { fill: var(--muted); text-anchor: middle; dominant-baseline: middle; pointer-events: none; }
  .cone { fill: #6ea8fe18; stroke: #6ea8fe55; stroke-width: 0.15; pointer-events: none; }
  .side-cone { fill: #6ea8fe22; stroke: #6ea8fe55; stroke-width: 0.12; pointer-events: none; }
  .sight { stroke: var(--warn); opacity: 0.45; pointer-events: none; }
  .side-floor { stroke: var(--line); }
  .side-ceiling { stroke: var(--muted); }
  .side-spk { fill: var(--accent-dim); stroke: var(--accent); stroke-width: 0.2; cursor: ns-resize; }
  .side-label { fill: var(--muted); text-anchor: middle; pointer-events: none; }
  .speaker { cursor: grab; }
  .speaker rect { fill: var(--accent-dim); stroke: var(--accent); stroke-width: 0.25; }
  .spk-label { fill: var(--text); text-anchor: middle; dominant-baseline: middle; pointer-events: none; }
  .spk-aim { stroke: var(--accent); opacity: 0.65; pointer-events: none; }
  .spk-handle { fill: var(--bg); stroke: var(--accent); stroke-width: 0.25; cursor: grab; }
  .sub { cursor: grab; }
  .sub rect { fill: #55c58a33; stroke: var(--ok); stroke-width: 0.25; }
  .sub.off { opacity: 0.35; }
  .listener { cursor: grab; fill: var(--warn); }
  .listener .hit { fill: transparent; }
  .aim { stroke: var(--warn); opacity: 0.5; pointer-events: none; }
  .yaw { fill: var(--bg); stroke: var(--warn); stroke-width: 0.3; cursor: grab; }
  .active, .active rect { cursor: grabbing; }
  .speaker:focus-visible rect, .speaker:focus-visible circle, .sub:focus-visible rect, .yaw:focus-visible, .spk-handle:focus-visible, .listener:focus-visible .hit, .listener:focus-visible circle { stroke: var(--text); stroke-width: 0.4; outline: none; }
  .listener:focus-visible .hit { fill: #ffffff22; }
</style>
