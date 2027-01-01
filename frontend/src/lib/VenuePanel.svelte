<script lang="ts">
  import { onDestroy, untrack } from 'svelte'
  import * as Go from '../../wailsjs/go/main/App'
  import { app } from './store.svelte'
  import type { project, render, venue } from '../../wailsjs/go/models'
  import {
    FILL_KINDS,
    FILL_DELAY_MAX,
    FILL_DELAY_MIN,
    FILL_GAIN_MAX,
    FILL_GAIN_MIN,
    FILL_HORIZ_MAX,
    FILL_HORIZ_MIN,
    FILL_LOWCUT_MAX,
    FILL_LOWCUT_MIN,
    FILL_STAGE_DEPTH,
    FILL_TILT_MAX,
    FILL_TILT_MIN,
    FILL_VERT_MAX,
    FILL_VERT_MIN,
    FILL_YAW_MAX,
    FILL_YAW_MIN,
    FILL_Z_MIN,
    areAllFillsMuted,
    buildFillSuggestKey,
    computeFillMinusMainDb,
    fillKindOf,
    fillLayoutKey,
    fillsOfKind,
    getFillDelayWarnings,
    getFillLoudWarning,
    getSideCoverageHint,
    parseAndClampFillField,
    sanitizeFillInput,
    sanitizeVenueSolo,
    type FillKind,
    type FillNumericField,
  } from './fills'
  import { venueMaxZ } from './sideView'

  const preset = $derived(app.venues.find((v) => v.id === app.proj?.venue.preset))
  const effectiveRT60Sec = $derived.by(() => {
    if (!preset || !app.proj) return 0
    const d = Math.min(Math.max(app.proj.reverb.audienceDensity, 0), 1)
    const scale = Math.max(app.proj.reverb.decayScale, 0.05)
    return preset.rt60Sec * scale * (1 - 0.25 * d)
  })

  function geom(s: project.Speaker) {
    if (!app.proj) return { elDeg: 0, dist: 0 }
    const dx = s.x - app.proj.listener.x
    const dy = s.y - app.proj.listener.y
    const dz = s.z - app.proj.listener.z
    const horiz = Math.hypot(dx, dy)
    return {
      elDeg: (Math.atan2(dz, horiz) * 180) / Math.PI,
      dist: Math.sqrt(dx * dx + dy * dy + dz * dz),
    }
  }

  function updateAim(s: project.Speaker, field: 'aimYawDeg' | 'aimTiltDeg', val: string) {
    const n = parseFloat(val)
    if (Number.isFinite(n)) s[field] = n
  }

  function avgTiltDeg(speakers: readonly project.Speaker[]): number {
    if (speakers.length === 0) return 0
    return speakers.reduce((acc, s) => acc + (s.aimTiltDeg ?? 0), 0) / speakers.length
  }

  function fmtSigned(v: number, digits = 1): string {
    const safe = Math.abs(v) < 0.05 ? 0 : v
    const fixed = safe.toFixed(digits)
    if (safe > 0) return `+${fixed}`
    return fixed
  }

  function fmtDeg(v: number): string {
    const r = Math.round(v)
    if (r === 0) return '0°'
    return r > 0 ? `+${r}°` : `−${Math.abs(r)}°`
  }

  const DIRECTIVITY_LABELS: Record<string, string> = {
    omni: '無指向',
    horn: 'ホーン',
    'line-array': 'ラインアレイ（簡易）',
    'line-array-detailed': 'ラインアレイ（詳細）',
  }

  function directivityLabel(mode: string | undefined): string {
    return DIRECTIVITY_LABELS[mode ?? 'omni'] ?? (mode || '無指向')
  }

  function frontRearDiff(cov: { bands?: readonly { hz: number; frontDb: number; rearDb: number }[] } | undefined, hz: number): number | null {
    const b = cov?.bands?.find((item) => Math.abs(item.hz - hz) < 1)
    if (!b) return null
    return b.frontDb - b.rearDb
  }

  function bandCenterDb(cov: { bands?: readonly { hz: number; centerDb: number }[] } | undefined, hz: number): number | null {
    const b = cov?.bands?.find((item) => Math.abs(item.hz - hz) < 1)
    if (!b) return null
    return b.centerDb
  }

  function meanCenterDb(cov: { bands?: readonly { centerDb: number }[] } | undefined): number | null {
    const bands = cov?.bands
    if (!bands || bands.length === 0) return null
    return bands.reduce((acc, b) => acc + b.centerDb, 0) / bands.length
  }

  const suggestion = $derived(app.arraySuggestion)
  const suggestDisabled = $derived(
    !app.proj || app.proj.venue.speakers.length === 0 || (app.proj.spatial.arrayElements ?? 0) <= 1 || app.suggesting,
  )

  // --- 系統ミュート・単独再生・補助スピーカー ---
  const fills = $derived(app.proj?.venue.fills ?? [])
  const mainMuted = $derived(Boolean(app.proj?.venue.mainMuted))
  const subMuted = $derived(Boolean(app.proj?.venue.subMuted))
  const subEnabled = $derived(app.proj?.sub.enabled === 'on')
  const solo = $derived(sanitizeVenueSolo(app.proj?.venue.solo))
  const fillMaxZ = $derived(venueMaxZ(app.proj?.reverb.ceilingHeightM))

  let openFillIds = $state<Record<string, boolean>>({})
  let fillDelaySugs = $state<Record<string, venue.FillDelaySuggestion | null>>({})
  let fillGainSugs = $state<Partial<Record<FillKind, render.FillGainSuggestion>>>({})
  let fillSuggestError = $state('')
  let fillApplying = $state<FillKind | null>(null)
  let fillSuggestTimer = 0
  let fillSuggestSeq = 0

  const fillSuggestKey = $derived(buildFillSuggestKey(app.proj))

  $effect(() => {
    const key = fillSuggestKey
    if (!key) {
      clearTimeout(fillSuggestTimer)
      fillSuggestSeq++
      fillDelaySugs = {}
      fillGainSugs = {}
      fillSuggestError = ''
      return
    }
    clearTimeout(fillSuggestTimer)
    const mine = ++fillSuggestSeq
    fillSuggestTimer = window.setTimeout(() => {
      void fetchFillSuggestions(mine, key)
    }, 200)
  })

  onDestroy(() => {
    clearTimeout(fillSuggestTimer)
  })

  /** 置いてある種類ごとの音量提案 */
  async function suggestGains(snap: project.Project): Promise<Partial<Record<FillKind, render.FillGainSuggestion>>> {
    const kinds = FILL_KINDS.map((k) => k.kind).filter((k) => fillsOfKind(snap.venue.fills, k).length > 0)
    return Object.fromEntries(await Promise.all(kinds.map(async (k) => [k, await Go.SuggestFillGain(snap, k)] as const)))
  }

  async function fetchFillSuggestions(mine: number, expectedKey: string) {
    const p = untrack(() => app.proj)
    if (!p || (p.venue.fills?.length ?? 0) === 0) return
    const snap = untrack(() => $state.snapshot(p) as project.Project)
    if (snap.venue.speakers.length === 0) {
      if (mine === fillSuggestSeq) {
        fillDelaySugs = {}
        fillGainSugs = {}
        fillSuggestError = ''
      }
      return
    }
    try {
      const [gainRes, delayList] = await Promise.all([
        suggestGains(snap),
        Promise.all(snap.venue.fills!.map((f, i) => Go.SuggestFillDelay(snap, i).then((res) => [f.id, res] as const))),
      ])
      if (mine !== fillSuggestSeq || untrack(() => fillSuggestKey) !== expectedKey) return
      const nextDelays: Record<string, venue.FillDelaySuggestion | null> = {}
      for (const [id, res] of delayList) nextDelays[id] = res
      fillDelaySugs = nextDelays
      fillGainSugs = gainRes
      fillSuggestError = ''
    } catch (e) {
      if (mine !== fillSuggestSeq) return
      fillSuggestError = e instanceof Error ? e.message : String(e)
    }
  }

  function toggleFillOpen(id: string) {
    openFillIds = { ...openFillIds, [id]: !openFillIds[id] }
  }

  function updateFillNum(f: project.Fill, field: FillNumericField, el: HTMLInputElement) {
    const next = parseAndClampFillField(field, el.value, {
      widthM: preset?.widthM ?? 80,
      depthM: preset?.depthM ?? 70,
      maxZ: fillMaxZ,
    })
    if (next === null) {
      el.value = String(f[field] ?? 0)
      return
    }
    f[field] = next
    el.value = String(next)
  }

  function updateFillInput(f: project.Fill, val: string) {
    f.input = sanitizeFillInput(val)
  }

  function removeFill(id: string) {
    app.removeFill(id)
    if (openFillIds[id]) {
      const copy = { ...openFillIds }
      delete copy[id]
      openFillIds = copy
    }
  }

  async function applyFillSuggestions(kind: FillKind) {
    if (!app.proj || fillsOfKind(app.proj.venue.fills, kind).length === 0) return
    if (app.proj.venue.speakers.length === 0) return
    const snap = $state.snapshot(app.proj) as project.Project
    const resetSeq = app.layoutResetSeq
    const layoutKey = fillLayoutKey(snap)
    const expectedSuggestKey = buildFillSuggestKey(snap)
    fillApplying = kind
    fillSuggestError = ''
    try {
      const [gainRes, delayList] = await Promise.all([
        Go.SuggestFillGain(snap, kind),
        Promise.all(
          snap.venue.fills!.flatMap((f, i) =>
            fillKindOf(f) === kind ? [Go.SuggestFillDelay(snap, i).then((res) => [f.id, res] as const)] : [],
          ),
        ),
      ])
      if (
        !app.proj?.venue.fills ||
        app.layoutResetSeq !== resetSeq ||
        fillLayoutKey(app.proj) !== layoutKey ||
        buildFillSuggestKey(app.proj) !== expectedSuggestKey
      ) {
        return
      }
      const delayById = new Map(delayList)
      const nextDelays = { ...fillDelaySugs }
      for (const f of fillsOfKind(app.proj.venue.fills, kind)) {
        const d = delayById.get(f.id)
        if (d) {
          f.delayMs = Number(d.delayMs.toFixed(1))
          nextDelays[f.id] = d
        }
        f.gainDb = Number(gainRes.gainDb.toFixed(1))
      }
      fillDelaySugs = nextDelays
    } catch (e) {
      fillSuggestError = e instanceof Error ? e.message : String(e)
    } finally {
      fillApplying = null
    }
  }
</script>

<section>
  <h2>会場</h2>
  {#if app.proj}
    <select value={app.proj.venue.preset} onchange={(e) => app.applyVenue(e.currentTarget.value)} aria-label="会場プリセット">
      {#each app.venues as v (v.id)}<option value={v.id}>{v.name}</option>{/each}
    </select>
    {#if preset}
      <div class="meta">
        横幅 {preset.widthM} m · 奥行き {preset.depthM} m · {app.proj.reverb.ceilingHeightM > 0 ? `天井高 ${app.proj.reverb.ceilingHeightM} m` : '野外(天井なし)'} · 残響時間 {effectiveRT60Sec.toFixed(2)} 秒
      </div>
    {/if}

    <h2 class="seat">座席(リスナー位置)</h2>
    <div class="seat-grid">
      <label>横 x<input type="number" step="0.5" bind:value={app.proj.listener.x} /></label>
      <label>奥 y<input type="number" step="0.5" bind:value={app.proj.listener.y} /></label>
      <label>耳高 z<input type="number" step="0.1" min="0.4" max="30" bind:value={app.proj.listener.z} /></label>
      <label>向き°<input type="number" step="5" bind:value={app.proj.listener.yawDeg} /></label>
    </div>
    <div class="meta">ステージ中央が原点(m)。x は右、y は客席側、z は床からの高さ。</div>

    <h2 class="seat">メインPA(高さ・向き)</h2>
    <div class="spk-list">
      {#each app.proj.venue.speakers as s (s.id)}
        {@const g = geom(s)}
        <div class="spk-card">
          <div class="spk-head">
            <strong>{s.id}</strong>
            <span class="meta-inline">距離 {g.dist.toFixed(1)} m · 仰角 {g.elDeg >= 0 ? '+' : ''}{g.elDeg.toFixed(1)}°</span>
          </div>
          <div class="seat-grid">
            <label>高さ z<input type="number" step="0.5" min="0.5" max="40" bind:value={s.z} /></label>
            <label>水平角°<input type="number" step="5" min="-180" max="180" value={s.aimYawDeg ?? 0} onchange={(e) => updateAim(s, 'aimYawDeg', e.currentTarget.value)} /></label>
            <label>仰俯角°<input type="number" step="2" min="-60" max="60" value={s.aimTiltDeg ?? 0} onchange={(e) => updateAim(s, 'aimTiltDeg', e.currentTarget.value)} /></label>
          </div>
        </div>
      {/each}
    </div>

    <div class="suggest-box">
      <button
        type="button"
        class="suggest-btn"
        disabled={suggestDisabled}
        onclick={() => app.requestArraySuggestion()}
      >
        {app.suggesting ? '角度を計算中…' : '客席に合わせて角度を提案'}
      </button>
      {#if app.proj.venue.speakers.length === 0}
        <div class="suggest-hint">メインスピーカーがありません</div>
      {:else if (app.proj.spatial.arrayElements ?? 0) <= 1}
        <div class="suggest-hint">素子数が2本以上のときに提案できます</div>
      {/if}
      {#if app.suggestError}
        <div class="suggest-err" role="alert">{app.suggestError}</div>
      {/if}
      {#if app.suggestNotice}
        <div class="suggest-notice" role="status">{app.suggestNotice}</div>
      {/if}
      {#if suggestion}
        {@const res = suggestion.res}
        {#if res.unavailable}
          <div class="suggest-card" role="region" aria-label="ラインアレイ角度の提案結果">
            <div class="suggest-title">提案結果</div>
            <div class="suggest-warn">この配置では角度を提案できません(スピーカーの位置か高さ、素子数を見直してください)</div>
            <div class="suggest-actions">
              <button type="button" onclick={() => app.dismissArraySuggestion()}>
                やめる
              </button>
            </div>
          </div>
        {:else}
        {@const base = suggestion.baseProj}
        {@const fr1Before = frontRearDiff(res.before, 1000)}
        {@const fr1After = frontRearDiff(res.after, 1000)}
        {@const fr8Before = frontRearDiff(res.before, 8000)}
        {@const fr8After = frontRearDiff(res.after, 8000)}
        {@const c1Before = bandCenterDb(res.before, 1000)}
        {@const c1After = bandCenterDb(res.after, 1000)}
        {@const c8Before = bandCenterDb(res.before, 8000)}
        {@const c8After = bandCenterDb(res.after, 8000)}
        {@const cMeanBefore = meanCenterDb(res.before)}
        {@const cMeanAfter = meanCenterDb(res.after)}
        {@const centerDropDb = cMeanBefore !== null && cMeanAfter !== null ? cMeanBefore - cMeanAfter : 0}
        {@const centerBandSpreadAfter = res.after.centerBandSpreadDb ?? 0}
        {@const baseMode = base.spatial.paDirectivity}
        {@const sameParams = !res.changedMode && res.tiltDeg === avgTiltDeg(base.venue.speakers) && res.splayDeg === (base.spatial.arraySplayDeg ?? 0) && res.curve === (base.spatial.arrayCurve ?? 1)}
        <div class="suggest-card" role="region" aria-label="ラインアレイ角度の提案結果">
          <div class="suggest-title">提案結果（未適用）</div>
          {#if res.changedMode}
            <div class="suggest-warn">
              {directivityLabel(baseMode)}から詳細ラインアレイに変わります{#if baseMode === 'omni'}。無指向は実際のスピーカーより均一に届く設定なので、数値上のばらつきが増えることがあります{/if}
            </div>
          {/if}
          {#if centerDropDb >= 3}
            <div class="suggest-warn">中央の直接音が約 {centerDropDb.toFixed(1)} dB 小さくなり、響きの割合が増えます</div>
          {/if}
          {#if centerBandSpreadAfter > 3}
            <div class="suggest-warn">中央の席の高域と中域の差が約 {centerBandSpreadAfter.toFixed(1)} dB 残ります</div>
          {/if}
          {#if res.noChangeNeeded}
            <div class="suggest-ok">現在の角度で十分です（変更不要）</div>
          {:else if sameParams}
            <div class="suggest-hint">これ以上ばらつきを改善できる候補が見つかりませんでした</div>
          {/if}
          {#if res.clamped}
            <div class="suggest-hint">探索範囲の端に到達しています</div>
          {/if}
          <table class="suggest-table">
            <thead>
              <tr><th>項目</th><th>現在</th><th>提案</th></tr>
            </thead>
            <tbody>
              <tr><td>傾き</td><td>{fmtDeg(avgTiltDeg(base.venue.speakers))}</td><td>{fmtDeg(res.tiltDeg)}</td></tr>
              <tr><td>開き角</td><td>{Math.round(base.spatial.arraySplayDeg ?? 0)}°</td><td>{Math.round(res.splayDeg)}°</td></tr>
              <tr><td>集中</td><td>{(base.spatial.arrayCurve ?? 1).toFixed(1)}</td><td>{res.curve.toFixed(1)}</td></tr>
              <tr><td>前後差 1k</td><td>{fr1Before === null ? '--' : `${fmtSigned(fr1Before)} dB`}</td><td>{fr1After === null ? '--' : `${fmtSigned(fr1After)} dB`}</td></tr>
              <tr><td>前後差 8k</td><td>{fr8Before === null ? '--' : `${fmtSigned(fr8Before)} dB`}</td><td>{fr8After === null ? '--' : `${fmtSigned(fr8After)} dB`}</td></tr>
              <tr><td>中央の大きさ 1k</td><td>{c1Before === null ? '--' : `${fmtSigned(c1Before)} dB`}</td><td>{c1After === null ? '--' : `${fmtSigned(c1After)} dB`}</td></tr>
              <tr><td>中央の大きさ 8k</td><td>{c8Before === null ? '--' : `${fmtSigned(c8Before)} dB`}</td><td>{c8After === null ? '--' : `${fmtSigned(c8After)} dB`}</td></tr>
              <tr><td>場所と音色のばらつき</td><td>{res.before.spreadDb.toFixed(1)} dB</td><td>{res.after.spreadDb.toFixed(1)} dB</td></tr>
            </tbody>
          </table>
          <div class="suggest-actions">
            <button
              type="button"
              class="primary"
              disabled={res.noChangeNeeded || sameParams}
              onclick={() => app.applyArraySuggestion()}
            >
              適用
            </button>
            <button type="button" onclick={() => app.dismissArraySuggestion()}>
              やめる
            </button>
          </div>
        </div>
        {/if}
      {/if}
    </div>

    <h2 class="seat">系統(ミュート / 単独再生)</h2>
    <div class="bus-grid" role="group" aria-label="系統ごとのミュートと単独再生">
      <div class="bus-row">
        <span class="bus-name">メイン</span>
        <button
          type="button"
          class="bus-btn mute"
          class:active={mainMuted}
          aria-pressed={mainMuted}
          aria-label="メインをミュート"
          onclick={() => app.toggleMainMute()}
        >ミュート</button>
        <button
          type="button"
          class="bus-btn solo"
          class:active={solo === 'main'}
          aria-pressed={solo === 'main'}
          aria-label="メインを単独再生"
          onclick={() => app.toggleSolo('main')}
        >単独</button>
      </div>
      <div class="bus-row">
        <span class="bus-name">サブ{#if !subEnabled}<span class="bus-off">(オフ)</span>{/if}</span>
        <button
          type="button"
          class="bus-btn mute"
          class:active={subMuted}
          aria-pressed={subMuted}
          aria-label="サブをミュート"
          onclick={() => app.toggleSubMute()}
        >ミュート</button>
        <button
          type="button"
          class="bus-btn solo"
          class:active={solo === 'sub'}
          aria-pressed={solo === 'sub'}
          aria-label="サブを単独再生"
          onclick={() => app.toggleSolo('sub')}
        >単独</button>
      </div>
      {#each FILL_KINDS as k (k.kind)}
        {@const count = fillsOfKind(fills, k.kind).length}
        {@const allMuted = areAllFillsMuted(app.proj.venue, k.kind)}
        <div class="bus-row">
          <span class="bus-name">{k.label}{#if count === 0}<span class="bus-off">(なし)</span>{/if}</span>
          <button
            type="button"
            class="bus-btn mute"
            class:active={allMuted}
            aria-pressed={allMuted}
            disabled={count === 0}
            aria-label={`${k.label}をすべてミュート`}
            onclick={() => app.toggleFillsMute(k.kind)}
          >ミュート</button>
          <button
            type="button"
            class="bus-btn solo"
            class:active={solo === k.solo}
            aria-pressed={solo === k.solo}
            disabled={count === 0 && solo !== k.solo}
            aria-label={`${k.label}を単独再生`}
            onclick={() => app.toggleSolo(k.solo)}
          >単独</button>
        </div>
      {/each}
    </div>

    <h2 class="seat">補助スピーカー</h2>
    {#if fillSuggestError}
      <div class="suggest-err" role="alert">{fillSuggestError}</div>
    {/if}
    {#each FILL_KINDS as k (k.kind)}
      {@const kindFills = fillsOfKind(fills, k.kind)}
      {#if kindFills.length === 0}
        <button type="button" class="suggest-btn fill-add" onclick={() => app.addDefaultFills(k.kind)}>
          {k.label}を追加
        </button>
      {:else}
        {@const gainSug = fillGainSugs[k.kind]}
        {@const loudWarning = getFillLoudWarning(gainSug, k.kind)}
        {@const minusMainDb = computeFillMinusMainDb(gainSug)}
        {@const coverageHint = k.kind === 'side' ? getSideCoverageHint(gainSug) : ''}
        <div class="fill-section" role="group" aria-label={k.label}>
          <div class="fill-kind">{k.label}</div>
          <div class="fill-actions">
            <button
              type="button"
              class="fill-action-btn"
              disabled={fillApplying !== null || app.proj.venue.speakers.length === 0}
              onclick={() => applyFillSuggestions(k.kind)}
            >
              {fillApplying === k.kind ? '計算中…' : '遅延と音量を提案どおりに直す'}
            </button>
            <button
              type="button"
              class="danger fill-del-all"
              aria-label={`${k.label}を全部削除`}
              onclick={() => app.clearFills(k.kind)}
            >
              全部削除
            </button>
          </div>

          {#if loudWarning}
            <div class="fill-warn" role="status">
              {loudWarning}{#if minusMainDb !== null}（代表席 補助−メイン {fmtSigned(minusMainDb)} dB）{/if}
            </div>
          {/if}
          {#if coverageHint}
            <div class="fill-warn" role="status">{coverageHint}</div>
          {/if}

          <div class="fill-list">
            {#each kindFills as f (f.id)}
              {@const isOpen = Boolean(openFillIds[f.id])}
              {@const dWarnings = getFillDelayWarnings(f.delayMs, fillDelaySugs[f.id])}
              <div class="fill-card" class:muted-card={Boolean(f.muted)}>
                <button
                  type="button"
                  class="fill-fold"
                  aria-expanded={isOpen}
                  aria-label={`${f.id} の設定を${isOpen ? '閉じる' : '開く'}`}
                  onclick={() => toggleFillOpen(f.id)}
                >
                  <span class="fill-fold-title">
                    {isOpen ? '▾' : '▸'} <strong>{f.id}</strong>
                    {#if dWarnings.length > 0}<span class="fill-warn-dot" title={dWarnings[0].message}>⚠</span>{/if}
                    {#if f.muted}<span class="fill-badge">ミュート</span>{/if}
                  </span>
                  <span class="meta-inline">{fmtSigned(f.gainDb)} dB / {f.delayMs.toFixed(1)} ms</span>
                </button>

                {#if isOpen}
                  <div class="fill-body">
                    {#each dWarnings as w (w.kind)}
                      <div class="fill-warn" role="status">{w.message}</div>
                    {/each}

                    <div class="fill-grid-3">
                      <label>
                        <span>横 x (m)</span>
                        <input
                          type="number"
                          step="0.5"
                          min={-(preset?.widthM ?? 80) / 2}
                          max={(preset?.widthM ?? 80) / 2}
                          value={f.x}
                          onchange={(e) => updateFillNum(f, 'x', e.currentTarget)}
                          aria-label={`${f.id} の横位置 x`}
                        />
                      </label>
                      <label>
                        <span>奥 y (m)</span>
                        <input
                          type="number"
                          step="0.5"
                          min={-FILL_STAGE_DEPTH}
                          max={preset?.depthM ?? 70}
                          value={f.y}
                          onchange={(e) => updateFillNum(f, 'y', e.currentTarget)}
                          aria-label={`${f.id} の奥位置 y`}
                        />
                      </label>
                      <label>
                        <span>高さ z (m)</span>
                        <input
                          type="number"
                          step="0.1"
                          min={FILL_Z_MIN}
                          max={fillMaxZ}
                          value={f.z}
                          onchange={(e) => updateFillNum(f, 'z', e.currentTarget)}
                          aria-label={`${f.id} の高さ z`}
                        />
                      </label>
                    </div>

                    <div class="fill-grid-3">
                      <label>
                        <span>向き°</span>
                        <input
                          type="number"
                          step="5"
                          min={FILL_YAW_MIN}
                          max={FILL_YAW_MAX}
                          value={f.aimYawDeg ?? 0}
                          onchange={(e) => updateFillNum(f, 'aimYawDeg', e.currentTarget)}
                          aria-label={`${f.id} の水平の向き`}
                        />
                      </label>
                      <label>
                        <span>傾き°</span>
                        <input
                          type="number"
                          step="1"
                          min={FILL_TILT_MIN}
                          max={FILL_TILT_MAX}
                          value={f.aimTiltDeg ?? 0}
                          onchange={(e) => updateFillNum(f, 'aimTiltDeg', e.currentTarget)}
                          aria-label={`${f.id} の上下の傾き`}
                        />
                      </label>
                      <label>
                        <span>入力</span>
                        <select
                          value={sanitizeFillInput(f.input)}
                          onchange={(e) => updateFillInput(f, e.currentTarget.value)}
                          aria-label={`${f.id} の入力チャンネル`}
                        >
                          <option value="mono">左右の合計</option>
                          <option value="left">左</option>
                          <option value="right">右</option>
                        </select>
                      </label>
                    </div>

                    <div class="fill-grid-3">
                      <label>
                        <span>音量 (dB)</span>
                        <input
                          type="number"
                          step="0.5"
                          min={FILL_GAIN_MIN}
                          max={FILL_GAIN_MAX}
                          value={f.gainDb}
                          onchange={(e) => updateFillNum(f, 'gainDb', e.currentTarget)}
                          aria-label={`${f.id} の音量`}
                        />
                      </label>
                      <label>
                        <span>遅延 (ms)</span>
                        <input
                          type="number"
                          step="0.1"
                          min={FILL_DELAY_MIN}
                          max={FILL_DELAY_MAX}
                          value={f.delayMs}
                          onchange={(e) => updateFillNum(f, 'delayMs', e.currentTarget)}
                          aria-label={`${f.id} の遅延`}
                        />
                      </label>
                      <label>
                        <span>低域カット (Hz)</span>
                        <input
                          type="number"
                          step="10"
                          min={FILL_LOWCUT_MIN}
                          max={FILL_LOWCUT_MAX}
                          value={f.lowCutHz}
                          onchange={(e) => updateFillNum(f, 'lowCutHz', e.currentTarget)}
                          aria-label={`${f.id} の低域カット周波数`}
                        />
                      </label>
                    </div>

                    <div class="fill-grid-2">
                      <label>
                        <span>水平の開き°</span>
                        <input
                          type="number"
                          step="5"
                          min={FILL_HORIZ_MIN}
                          max={FILL_HORIZ_MAX}
                          value={f.horizDeg}
                          onchange={(e) => updateFillNum(f, 'horizDeg', e.currentTarget)}
                          aria-label={`${f.id} の水平の開き角`}
                        />
                      </label>
                      <label>
                        <span>垂直の開き°</span>
                        <input
                          type="number"
                          step="5"
                          min={FILL_VERT_MIN}
                          max={FILL_VERT_MAX}
                          value={f.vertDeg}
                          onchange={(e) => updateFillNum(f, 'vertDeg', e.currentTarget)}
                          aria-label={`${f.id} の垂直の開き角`}
                        />
                      </label>
                    </div>

                    <div class="fill-card-actions">
                      <button
                        type="button"
                        class="bus-btn mute"
                        class:active={Boolean(f.muted)}
                        aria-pressed={Boolean(f.muted)}
                        aria-label={`${f.id} をミュート`}
                        onclick={() => (f.muted = !f.muted)}
                      >
                        ミュート
                      </button>
                      <button
                        type="button"
                        class="danger"
                        aria-label={`${f.id} を削除`}
                        onclick={() => removeFill(f.id)}
                      >
                        削除
                      </button>
                    </div>
                  </div>
                {/if}
              </div>
            {/each}
          </div>
        </div>
      {/if}
    {/each}
  {/if}
</section>

<style>
  select { width: 100%; }
  .meta { color: var(--muted); font-size: 11px; margin-top: 6px; line-height: 1.6; }
  .meta-inline { color: var(--muted); font-size: 10px; font-variant-numeric: tabular-nums; }
  .seat { margin-top: 14px; }
  .seat-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 6px; }
  .seat-grid label { display: flex; align-items: center; justify-content: space-between; gap: 4px; color: var(--muted); font-size: 11px; }
  .seat-grid input { width: 6.5ch; }
  .spk-list { display: flex; flex-direction: column; gap: 8px; }
  .spk-card { background: var(--panel-2); border: 1px solid var(--line); border-radius: 5px; padding: 6px 8px; }
  .spk-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 5px; font-size: 12px; }
  .suggest-box { margin-top: 10px; display: flex; flex-direction: column; gap: 6px; min-width: 0; max-width: 100%; }
  .suggest-btn { width: 100%; font-size: 12px; padding: 5px 8px; white-space: normal; line-height: 1.3; }
  .suggest-card { background: var(--panel-2); border: 1px solid var(--accent); border-radius: 5px; padding: 7px 8px; display: flex; flex-direction: column; gap: 6px; min-width: 0; max-width: 100%; }
  .suggest-title { font-size: 11px; font-weight: 600; color: var(--text); }
  .suggest-warn { font-size: 10px; color: var(--warn); line-height: 1.35; overflow-wrap: anywhere; }
  .suggest-ok { font-size: 10px; color: var(--ok); line-height: 1.35; overflow-wrap: anywhere; }
  .suggest-hint { font-size: 10px; color: var(--muted); line-height: 1.35; overflow-wrap: anywhere; }
  .suggest-err { font-size: 10px; color: var(--danger); line-height: 1.35; overflow-wrap: anywhere; }
  .suggest-notice { font-size: 10px; color: var(--warn); line-height: 1.35; overflow-wrap: anywhere; }
  .suggest-table { width: 100%; border-collapse: collapse; font-size: 11px; font-variant-numeric: tabular-nums; table-layout: fixed; }
  .suggest-table th, .suggest-table td { padding: 2px 2px; border-bottom: 1px solid var(--line); text-align: right; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .suggest-table th:first-child, .suggest-table td:first-child { text-align: left; color: var(--muted); width: 46%; white-space: normal; overflow: visible; text-overflow: clip; overflow-wrap: anywhere; line-height: 1.25; }
  .suggest-table th { color: var(--muted); font-weight: 500; font-size: 10px; }
  .suggest-actions { display: flex; gap: 6px; }
  .suggest-actions button { flex: 1; font-size: 11px; padding: 4px 6px; }
  .bus-grid { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
  .bus-row { display: grid; grid-template-columns: minmax(0, 1fr) auto auto; align-items: center; gap: 4px; }
  .bus-name { font-size: 11px; color: var(--text); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .bus-off { color: var(--muted); font-size: 10px; margin-left: 3px; }
  .bus-btn { padding: 2px 7px; font-size: 11px; white-space: nowrap; }
  .bus-btn.mute.active { border-color: var(--danger); color: var(--danger); background: color-mix(in srgb, var(--danger) 14%, var(--bg)); }
  .bus-btn.solo.active { border-color: var(--warn); color: var(--warn); background: color-mix(in srgb, var(--warn) 14%, var(--bg)); }
  .fill-section { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
  .fill-kind { font-size: 11px; font-weight: 600; color: var(--text); }
  .fill-section + .fill-section, .fill-section + .fill-add, .fill-add + .fill-section, .fill-add + .fill-add { margin-top: 8px; }
  .fill-actions { display: flex; flex-wrap: wrap; gap: 5px; }
  .fill-action-btn { flex: 1 1 auto; font-size: 11px; padding: 4px 6px; white-space: normal; line-height: 1.25; }
  .fill-del-all { font-size: 11px; padding: 4px 8px; white-space: nowrap; }
  .fill-warn { font-size: 10.5px; line-height: 1.35; padding: 4px 7px; border-radius: 4px; border: 1px solid color-mix(in srgb, var(--warn) 55%, var(--line)); background: color-mix(in srgb, var(--warn) 10%, var(--bg)); color: var(--warn); overflow-wrap: anywhere; }
  .fill-list { display: flex; flex-direction: column; gap: 5px; min-width: 0; }
  .fill-card { background: var(--panel-2); border: 1px solid var(--line); border-radius: 5px; min-width: 0; }
  .fill-card.muted-card { opacity: 0.72; }
  .fill-fold { width: 100%; display: flex; align-items: center; justify-content: space-between; gap: 6px; background: none; border: none; border-radius: 5px; padding: 5px 7px; font-size: 11.5px; text-align: left; min-width: 0; }
  .fill-fold:hover { background: color-mix(in srgb, var(--panel) 50%, var(--panel-2)); }
  .fill-fold-title { display: flex; align-items: center; gap: 4px; min-width: 0; }
  .fill-warn-dot { color: var(--warn); font-size: 11px; }
  .fill-badge { font-size: 9.5px; color: var(--danger); border: 1px solid var(--danger); border-radius: 999px; padding: 0 4px; white-space: nowrap; }
  .fill-body { border-top: 1px solid var(--line); padding: 6px 7px; display: flex; flex-direction: column; gap: 6px; min-width: 0; }
  .fill-grid-3 { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 5px; min-width: 0; }
  .fill-grid-2 { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 5px; min-width: 0; }
  .fill-grid-3 label, .fill-grid-2 label { display: flex; flex-direction: column; gap: 2px; font-size: 10px; color: var(--muted); min-width: 0; }
  .fill-grid-3 input, .fill-grid-3 select, .fill-grid-2 input { width: 100%; min-width: 0; padding: 2px 4px; font-size: 11px; font-variant-numeric: tabular-nums; }
  .fill-card-actions { display: flex; justify-content: flex-end; gap: 5px; }
  .fill-card-actions button { font-size: 11px; padding: 2px 8px; }
</style>
