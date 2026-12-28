<script lang="ts">
  import { app } from './store.svelte'
  import type { project } from '../../wailsjs/go/models'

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
</style>
