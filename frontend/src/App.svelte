<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import { app } from './lib/store.svelte'
  import SourcesPanel from './lib/SourcesPanel.svelte'
  import VenuePanel from './lib/VenuePanel.svelte'
  import VenueMap from './lib/VenueMap.svelte'
  import Spectrum from './lib/Spectrum.svelte'
  import ParamPanel from './lib/ParamPanel.svelte'
  import Waveform from './lib/Waveform.svelte'
  import Transport from './lib/Transport.svelte'
  import ExportDialog from './lib/ExportDialog.svelte'
  import SettingsDialog from './lib/SettingsDialog.svelte'
  import { MUTE_SOLO_BANNER_TEXT, isSystemMuteOrSoloActive } from './lib/fills'

  let showExport = $state(false)
  let showSettings = $state(false)
  const muteSoloActive = $derived(isSystemMuteOrSoloActive(app.proj?.venue))

  // 中央に表示するもの: 会場マップ / スペクトラム。選んだ表示は次回の起動でも使う
  type CenterView = 'map' | 'spectrum'
  const CENTER_KEY = 'tottemolive.centerView'
  function loadCenterView(): CenterView {
    try {
      return localStorage.getItem(CENTER_KEY) === 'spectrum' ? 'spectrum' : 'map'
    } catch {
      return 'map' // ストレージが使えなくても動く
    }
  }
  let centerView = $state<CenterView>(loadCenterView())
  function chooseCenter(v: CenterView) {
    centerView = v
    try {
      localStorage.setItem(CENTER_KEY, v)
    } catch {
      // 保存できなくても動作には影響しない
    }
  }

  onMount(() => {
    app.init().catch((e) => app.fail(e))
  })

  // Projectが変わったら、200ms待ってプレビューを作り直す(連続した変更は1回にまとまる)
  // 提案の表示中にプロジェクトが変わった場合は提案を破棄する
  $effect(() => {
    if (!app.proj) return
    const key = JSON.stringify(app.proj)
    untrack(() => {
      app.checkSuggestionValidity(key)
      app.schedulePreview()
    })
  })

  // 原音(A/B用)は、素材・ゲインが変わったときだけ作り直す
  $effect(() => {
    if (!app.proj) return
    const key = JSON.stringify(app.proj.sources.map((s) => [s.path, s.gainDb]))
    untrack(() => key && app.scheduleOriginal())
  })
</script>

<div class="app">
  <header>
    <strong class="brand">TottemoLive</strong>
    <button onclick={() => app.newProject()}>新規</button>
    <button onclick={() => app.openProject()}>開く…</button>
    <button onclick={() => app.saveProject()}>保存</button>
    <button onclick={() => app.saveProject(true)}>名前を付けて保存…</button>
    <span class="path" title={app.projectPath}>{app.projectPath || '(未保存)'}</span>
    {#if muteSoloActive}
      <div class="mute-alert" role="status">
        <span>{MUTE_SOLO_BANNER_TEXT}</span>
        <button type="button" class="mute-clear" onclick={() => app.clearMuteAndSolo()}>解除</button>
      </div>
    {/if}
    <button onclick={() => (showSettings = true)}>設定…</button>
    <button class="primary" onclick={() => (showExport = true)}>書き出し…</button>
  </header>

  <main>
    <aside class="left">
      <SourcesPanel />
      <VenuePanel />
    </aside>
    <div class="center">
      <div class="tabs" role="tablist" aria-label="中央の表示">
        <button role="tab" aria-selected={centerView === 'map'} class:active={centerView === 'map'} onclick={() => chooseCenter('map')}>会場マップ</button>
        <button role="tab" aria-selected={centerView === 'spectrum'} class:active={centerView === 'spectrum'} onclick={() => chooseCenter('spectrum')}>スペクトラム</button>
      </div>
      <div class="view" class:scrollable={centerView === 'map'}>
        {#if centerView === 'map'}<VenueMap />{:else}<Spectrum />{/if}
      </div>
    </div>
    <aside class="right"><ParamPanel /></aside>
  </main>

  <footer>
    <Transport />
    <Waveform />
  </footer>

  {#if app.toast}
    <div class="toast" role="status">{app.toast}</div>
  {/if}
  {#if showExport}
    <ExportDialog onclose={() => (showExport = false)} />
  {/if}
  {#if showSettings}
    <SettingsDialog onclose={() => (showSettings = false)} />
  {/if}
</div>

<style>
  .app { display: grid; grid-template-rows: auto minmax(0, 1fr) auto; height: 100%; }
  header { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 8px; padding: 8px 12px; border-bottom: 1px solid var(--line); background: var(--panel); min-width: 0; }
  .brand { margin-right: 10px; letter-spacing: 0.05em; flex-shrink: 0; }
  .path { flex: 1 1 80px; min-width: 0; color: var(--muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; direction: rtl; text-align: left; padding: 0 8px; }
  .mute-alert { display: flex; align-items: center; gap: 6px; padding: 2px 6px 2px 8px; border: 1px solid var(--warn); border-radius: 5px; background: color-mix(in srgb, var(--warn) 14%, var(--bg)); color: var(--warn); font-size: 11px; max-width: 100%; min-width: 0; }
  .mute-alert span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .mute-clear { padding: 1px 6px; font-size: 11px; border-color: var(--warn); color: var(--text); flex-shrink: 0; }
  main { display: grid; grid-template-columns: 300px minmax(0, 1fr) 380px; grid-template-rows: minmax(0, 1fr); min-height: 0; }
  aside, .center { padding: 12px; min-height: 0; overflow-y: auto; }
  .left { border-right: 1px solid var(--line); display: flex; flex-direction: column; gap: 18px; }
  .right { border-left: 1px solid var(--line); overflow: hidden; }
  .center { overflow-y: auto; overflow-x: hidden; display: flex; flex-direction: column; }
  .tabs { display: flex; flex-shrink: 0; margin-bottom: 8px; }
  .tabs button { border-radius: 0; }
  .tabs button:first-child { border-radius: 5px 0 0 5px; }
  .tabs button:last-child { border-radius: 0 5px 5px 0; margin-left: -1px; }
  .tabs button.active { background: var(--accent-dim); border-color: var(--accent); }
  .view { flex: 1; min-height: 0; }
  .view.scrollable { flex: 1 0 auto; display: flex; flex-direction: column; }
  footer { border-top: 1px solid var(--line); padding: 10px 12px 12px; display: grid; gap: 10px; background: var(--panel); }
  .toast { position: fixed; bottom: 150px; left: 50%; transform: translateX(-50%); background: var(--panel-2); border: 1px solid var(--warn); border-radius: 6px; padding: 8px 14px; max-width: 70vw; z-index: 20; }
</style>
