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
</style>
