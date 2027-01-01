import { untrack } from 'svelte'
import * as Go from '../../wailsjs/go/main/App'
import { EventsOn, OnFileDrop } from '../../wailsjs/runtime/runtime'
import type { main, params, project, render, venue } from '../../wailsjs/go/models'
import { player } from './player.svelte'
import { parseBandSeries, type BandSeries } from './spectrum'
import {
  FILL_KINDS,
  areAllFillsMuted,
  clearAllMuteAndSolo,
  fillLayoutKey,
  fillsOfKind,
  replaceFillsOfKind,
  toggleVenueSolo,
  type FillKind,
  type VenueSolo,
} from './fills'
import type { HeatmapMode } from './mainHeatmap'
import {
  consumeAppliedBaselineHandoff,
  updateSuggestSnapshotMode,
  type AppliedBaselinePayload,
  type SuggestViewSnapshot,
} from './suggestHandoff'

export interface ArraySuggestionState {
  res: render.ArraySuggestion
  baseProj: project.Project
  baseKey: string
  resetSeq: number
}

export type AppliedBaselineHandoff = AppliedBaselinePayload

const PREVIEW_DEBOUNCE_MS = 200
/** これより長い曲では、曲全体の前に、再生位置の周辺だけを先に処理する(先行プレビュー) */
const WINDOW_MIN_SONG_SEC = 45

function message(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

/** アプリ全体の状態。Project はここで持ち、変更から200ms待って区間プレビューを作り直す。 */
class AppState {
  proj = $state<project.Project | null>(null)
  specs = $state<params.ParamSpec[]>([])
  venues = $state<venue.Preset[]>([])
  presets = $state<project.SoundPresetInfo[]>([])
  infos = $state<Record<string, main.SourceInfo>>({})
  peaks = $state<Record<string, number[]>>({})
  projectPath = $state('')
  /** Demucsが使えるか(任意機能) */
  stemAvailable = $state(false)
  /** ステム分離中の音源ID → ジョブIDと進捗 */
  separating = $state<Record<string, { jobId: string; ratio: number }>>({})
  /** 進行中のプレビュー作成の数 */
  busy = $state(0)
  /** 会場プリセット変更・プロジェクト読込・新規作成で増える通し番号(配置比較元の破棄判定用) */
  layoutResetSeq = $state(0)
  /** ラインアレイ角度提案の状態(適用まで app.proj は変えない) */
  arraySuggestion = $state<ArraySuggestionState | null>(null)
  suggesting = $state(false)
  suggestError = $state('')
  suggestNotice = $state('')
  /** 提案適用時に VenueMap へ変更前の配置を比較元として引き渡す */
  appliedBaseline = $state<AppliedBaselineHandoff | null>(null)
  /** 補助スピーカーの追加時に、比較元が未設定なら追加前を比較元として引き渡す */
  pendingFillBaseline = $state<AppliedBaselineHandoff | null>(null)
  /** 提案プレビュー開始前の表示状態(VenueMap の作り直しを跨いで保持する) */
  suggestViewSnapshot: SuggestViewSnapshot | null = null
  toast = $state('')

  private timer = 0
  private origTimer = 0
  private seq = 0
  private origSeq = 0
  private suggestSeq = 0
  private appliedBaselineSeq = 0
  private fillBaselineSeq = 0
  /** 種類ごとに数える(続けて両方を追加しても、先の結果を捨てない) */
  private addFillSeq: Record<FillKind, number> = { front: 0, side: 0, delay: 0 }
  /** 先行プレビューの要求の通し番号(新しい要求や曲全体の到着で、古いものを捨てる) */
  private winSeq = 0
  /** 処理中のプレビューのプロジェクト(窓の外へシークされたとき、同じ値で窓を作り直す)。無ければ null */
  private pending: project.Project | null = null
  private toastTimer = 0

  async init() {
    player.onWindowMiss = (sec) => {
      if (this.pending) void this.renderWindow(this.pending, sec, false, this.seq)
    }
    const [proj, specs, venues, presets] = await Promise.all([
      Go.NewProject(),
      Go.ListParams(),
      Go.ListVenues(),
      Go.ListSoundPresets(),
    ])
    this.proj = proj
    this.specs = specs
    this.venues = venues
    this.presets = presets
    OnFileDrop((_x, _y, paths) => {
      void this.addPaths(paths)
    }, false)
    this.stemAvailable = await Go.StemSeparationAvailable()
    // 設定(キャッシュの置き場所・オン/オフ)が変わると、処理中のプレビューは中断され、配信中のプレビューのURLも切れる。作り直す
    EventsOn('settings:applied', () => {
      this.schedulePreview()
      this.scheduleOriginal()
    })
    // separate:* イベントの中身は Go側 app.go の SeparateProgressEvent / SeparateDoneEvent / SeparateErrorEvent
    EventsOn('separate:progress', (e: { sourceId: string; ratio: number }) => {
      const cur = this.separating[e.sourceId]
      if (cur) cur.ratio = e.ratio
    })
    EventsOn('separate:done', (e: { sourceId: string; vocals: main.SourceInfo; backing: main.SourceInfo }) =>
      this.replaceWithStems(e.sourceId, e.vocals, e.backing),
    )
    EventsOn('separate:error', (e: { sourceId: string; message: string }) => {
      delete this.separating[e.sourceId]
      this.notify(`ステム分離: ${e.message}`)
    })
  }

  // --- ステム分離 ---

  async separate(sourceId: string) {
    try {
      const jobId = await Go.SeparateSource(sourceId)
      this.separating[sourceId] = { jobId, ratio: 0 }
    } catch (e) {
      this.fail(e)
    }
  }

  cancelSeparate(sourceId: string) {
    const job = this.separating[sourceId]
    if (job) void Go.CancelJob(job.jobId)
  }

  /** 分離が終わったら、元の音源を「ボーカル」「伴奏」の2本に置き換える(ゲインは引き継ぐ)。 */
  private replaceWithStems(sourceId: string, vocals: main.SourceInfo, backing: main.SourceInfo) {
    delete this.separating[sourceId]
    if (!this.proj) return
    const i = this.proj.sources.findIndex((s) => s.id === sourceId)
    if (i < 0) return
    const gainDb = this.proj.sources[i].gainDb
    for (const info of [vocals, backing]) {
      this.infos[info.id] = info
      void this.loadPeaks(info.id)
    }
    this.proj.sources.splice(
      i,
      1,
      { id: vocals.id, path: vocals.path, role: 'vocal', gainDb },
      { id: backing.id, path: backing.path, role: 'backing', gainDb },
    )
    delete this.infos[sourceId]
    delete this.peaks[sourceId]
    this.notify('ボーカルと伴奏に分離しました')
  }

  notify(msg: string) {
    this.toast = msg
    clearTimeout(this.toastTimer)
    this.toastTimer = window.setTimeout(() => (this.toast = ''), 5000)
  }

  fail(e: unknown) {
    this.notify(message(e))
  }

  /** 曲の長さ(最長の音源) */
  get duration(): number {
    if (!this.proj) return 0
    return Math.max(0, ...this.proj.sources.map((s) => this.infos[s.id]?.durationSec ?? 0))
  }

  // --- 素材 ---

  async addFiles() {
    try {
      this.attach(await Go.OpenAudioFiles())
    } catch (e) {
      this.fail(e)
    }
  }

  async addPaths(paths: string[]) {
    try {
      this.attach(await Go.AddAudioFiles(paths))
    } catch (e) {
      this.fail(e)
    }
  }

  private attach(infos: main.SourceInfo[]) {
    if (!this.proj) return
    for (const info of infos) {
      this.infos[info.id] = info
      const role = this.proj.sources.length === 0 ? 'mix' : 'backing'
      this.proj.sources.push({ id: info.id, path: info.path, role, gainDb: 0 })
      void this.loadPeaks(info.id)
    }
  }

  async loadPeaks(id: string) {
    try {
      this.peaks[id] = await Go.GetPeaks(id, 1600)
    } catch (e) {
      this.fail(e)
    }
  }

  removeSource(id: string) {
    if (!this.proj) return
    this.proj.sources = this.proj.sources.filter((s) => s.id !== id)
    delete this.infos[id]
    delete this.peaks[id]
  }

  // --- プロジェクト ---

  async newProject() {
    this.dismissArraySuggestion(this.arraySuggestion ? 'プロジェクトが変更されたため、提案を破棄しました' : '')
    this.pendingFillBaseline = null
    this.proj = await Go.NewProject()
    this.infos = {}
    this.peaks = {}
    this.projectPath = ''
    this.layoutResetSeq++
  }

  async openProject() {
    try {
      const path = await Go.ChooseProjectToOpen()
      if (!path) return
      const p = await Go.LoadProject(path)
      const infos: Record<string, main.SourceInfo> = {}
      for (const s of p.sources) {
        try {
          const [info] = await Go.AddAudioFiles([s.path])
          if (info) infos[s.id] = { ...info, id: s.id }
        } catch {
          this.notify(`音源を読めません: ${s.path}`)
        }
      }
      this.dismissArraySuggestion(this.arraySuggestion ? 'プロジェクトが変更されたため、提案を破棄しました' : '')
      this.pendingFillBaseline = null
      this.proj = p
      this.infos = infos
      this.peaks = {}
      this.projectPath = path
      this.layoutResetSeq++
      for (const s of p.sources) if (infos[s.id]) void this.loadPeaks(s.id)
    } catch (e) {
      this.fail(e)
    }
  }

  async saveProject(saveAs = false) {
    if (!this.proj) return
    try {
      let path = this.projectPath
      if (!path || saveAs) path = await Go.ChooseProjectSavePath()
      if (!path) return
      await Go.SaveProject(path, this.proj)
      this.projectPath = path
      this.notify('保存しました')
    } catch (e) {
      this.fail(e)
    }
  }

  // --- 会場・プリセット ---

  async applyVenue(id: string) {
    if (!this.proj) return
    try {
      this.dismissArraySuggestion(this.arraySuggestion ? 'プロジェクトが変更されたため、提案を破棄しました' : '')
      this.pendingFillBaseline = null
      this.proj = await Go.ApplyVenue(this.proj, id)
      this.layoutResetSeq++
    } catch (e) {
      this.fail(e)
    }
  }

  // --- 補助スピーカー(フロントフィル・サイドアレイ・ディレイスピーカー)・ミュート/単独再生 ---

  async addDefaultFills(kind: FillKind) {
    if (!this.proj) return
    const beforeProj = $state.snapshot(this.proj) as project.Project
    const beforeLayoutKey = fillLayoutKey(beforeProj)
    const resetSeq = this.layoutResetSeq
    const mine = ++this.addFillSeq[kind]
    try {
      const add = { front: Go.AddDefaultFrontFills, side: Go.AddDefaultSideArrays, delay: Go.AddDefaultDelaySpeakers }[kind]
      const next = await add(beforeProj)
      if (mine !== this.addFillSeq[kind] || !this.proj || this.layoutResetSeq !== resetSeq) return
      if (fillLayoutKey(this.proj) !== beforeLayoutKey) return
      // 既存の比較元がなければ追加前を比較元にする(VenueMap 側で判定)
      this.pendingFillBaseline = {
        seq: ++this.fillBaselineSeq,
        proj: beforeProj,
        presetId: beforeProj.venue.preset,
        resetSeq,
      }
      // 待つ間に編集された、ほかの種類はそのまま残す
      this.proj.venue.fills = replaceFillsOfKind(this.proj.venue.fills, kind, fillsOfKind(next.venue.fills, kind))
    } catch (e) {
      if (mine === this.addFillSeq[kind]) this.fail(e)
    }
  }

  consumePendingFillBaseline(): AppliedBaselineHandoff | null {
    const cur = this.pendingFillBaseline
    if (!cur) return null
    this.pendingFillBaseline = null
    if (cur.resetSeq !== this.layoutResetSeq) return null
    return cur
  }

  clearFills(kind: FillKind) {
    if (!this.proj) return
    this.proj.venue.fills = replaceFillsOfKind(this.proj.venue.fills, kind, [])
    this.clearOrphanFillSolo()
  }

  removeFill(id: string) {
    if (!this.proj) return
    this.proj.venue.fills = (this.proj.venue.fills ?? []).filter((f) => f.id !== id)
    this.clearOrphanFillSolo()
  }

  /** 単独再生中の種類が1台も無くなったら解除する(無音のままにしない) */
  private clearOrphanFillSolo() {
    if (!this.proj) return
    const k = FILL_KINDS.find((k) => k.solo === this.proj?.venue.solo)
    if (k && fillsOfKind(this.proj.venue.fills, k.kind).length === 0) this.proj.venue.solo = ''
  }

  clearMuteAndSolo() {
    if (!this.proj) return
    const cleared = clearAllMuteAndSolo(this.proj.venue)
    this.proj.venue.mainMuted = cleared.mainMuted
    this.proj.venue.subMuted = cleared.subMuted
    this.proj.venue.solo = cleared.solo
    this.proj.venue.fills = cleared.fills
  }

  toggleMainMute() {
    if (!this.proj) return
    this.proj.venue.mainMuted = !this.proj.venue.mainMuted
  }

  toggleSubMute() {
    if (!this.proj) return
    this.proj.venue.subMuted = !this.proj.venue.subMuted
  }

  toggleFillsMute(kind: FillKind) {
    if (!this.proj) return
    const fills = fillsOfKind(this.proj.venue.fills, kind)
    if (fills.length === 0) return
    const nextMuted = !areAllFillsMuted(this.proj.venue, kind)
    for (const f of fills) f.muted = nextMuted
  }

  toggleSolo(target: Exclude<VenueSolo, ''>) {
    if (!this.proj) return
    this.proj.venue.solo = toggleVenueSolo(this.proj.venue.solo, target)
  }

  // --- ラインアレイ角度提案 ---

  async requestArraySuggestion() {
    if (!this.proj) return
    const baseProj = $state.snapshot(this.proj) as project.Project
    const baseKey = JSON.stringify(baseProj)
    const resetSeq = this.layoutResetSeq
    const mine = ++this.suggestSeq
    this.suggesting = true
    this.suggestError = ''
    this.suggestNotice = ''
    try {
      const res = await Go.SuggestArray(baseProj)
      if (mine !== this.suggestSeq) return
      this.suggesting = false
      // Go 側で新しい要求・終了により中断された場合は空(Version 0)が返る
      if (!res || !res.project || !res.project.version) return
      const curKey = this.proj ? JSON.stringify($state.snapshot(this.proj)) : ''
      if (curKey !== baseKey || this.layoutResetSeq !== resetSeq) {
        this.arraySuggestion = null
        this.suggestNotice = '計算中にプロジェクトが変更されたため、提案を破棄しました'
        return
      }
      this.arraySuggestion = { res, baseProj, baseKey, resetSeq }
    } catch (e) {
      if (mine !== this.suggestSeq) return
      this.suggesting = false
      this.suggestError = message(e)
    }
  }

  applyArraySuggestion() {
    const s = this.arraySuggestion
    if (!s || s.res.unavailable) return
    this.appliedBaseline = {
      seq: ++this.appliedBaselineSeq,
      proj: s.baseProj,
      presetId: s.baseProj.venue.preset,
      resetSeq: s.resetSeq,
    }
    this.suggestViewSnapshot = null
    this.suggestSeq++
    this.suggesting = false
    this.arraySuggestion = null
    this.suggestError = ''
    this.suggestNotice = ''
    this.proj = s.res.project
  }

  consumeAppliedBaseline(): AppliedBaselineHandoff | null {
    const { consumed, nextApplied } = consumeAppliedBaselineHandoff(this.appliedBaseline)
    this.appliedBaseline = nextApplied
    return consumed
  }

  updateSuggestViewMode(nextMode: HeatmapMode) {
    this.suggestViewSnapshot = updateSuggestSnapshotMode(this.suggestViewSnapshot, nextMode)
  }

  dismissArraySuggestion(notice = '') {
    this.suggestSeq++
    this.suggesting = false
    this.arraySuggestion = null
    this.suggestError = ''
    this.suggestNotice = notice
  }

  checkSuggestionValidity(curProjJson: string) {
    const s = this.arraySuggestion
    if (!s) return
    if (this.layoutResetSeq !== s.resetSeq || curProjJson !== s.baseKey) {
      this.arraySuggestion = null
      this.suggestNotice = 'プロジェクトが変更されたため、提案を破棄しました'
    }
  }

  async refreshPresets() {
    this.presets = await Go.ListSoundPresets()
  }

  async applyPreset(name: string) {
    if (!this.proj) return
    try {
      this.proj = await Go.ApplySoundPreset(this.proj, name)
    } catch (e) {
      this.fail(e)
    }
  }

  async savePreset(name: string) {
    if (!this.proj) return
    try {
      await Go.SaveSoundPreset(name, this.proj)
      await this.refreshPresets()
      this.notify(`プリセット「${name}」を保存しました`)
    } catch (e) {
      this.fail(e)
    }
  }

  async deletePreset(name: string) {
    try {
      await Go.DeleteSoundPreset(name)
      await this.refreshPresets()
    } catch (e) {
      this.fail(e)
    }
  }

  // --- プレビュー ---

  /** 変更から200ms待ってからプレビューを作り直す。連続した変更は1回にまとまる。 */
  schedulePreview() {
    clearTimeout(this.timer)
    this.timer = window.setTimeout(() => void this.renderPreview(), PREVIEW_DEBOUNCE_MS)
  }

  /** 原音(A/B用)の作り直しを予約する。素材・ゲインが変わったときだけ呼ぶ。 */
  scheduleOriginal() {
    clearTimeout(this.origTimer)
    this.origTimer = window.setTimeout(() => void this.renderOriginal(), PREVIEW_DEBOUNCE_MS)
  }

  private async renderPreview() {
    const p = untrack(() => this.proj)
    if (!p || p.sources.length === 0) return
    const mine = ++this.seq
    const snap = $state.snapshot(p) as project.Project
    this.busy++
    this.pending = snap
    try {
      // 先に、いまの再生位置の周辺だけを処理して聴けるようにする(曲全体の処理はその後)。短い曲は全体もすぐ終わるので省く
      if (this.duration > WINDOW_MIN_SONG_SEC) await this.renderWindow(snap, player.position, true, mine)
      if (mine !== this.seq) return
      const r = await Go.RenderPreview(snap)
      // URLが空なのは、新しい要求に追い越されて中断された印。古い結果は捨てる
      if (!r.url || mine !== this.seq) return
      // PA出力の帯域レベル(スペクトラム表示で耳に届く音に重ねる)。取れなくても再生は続ける
      const pa = await this.fetchPASeries(r)
      if (mine !== this.seq) return
      // 再生位置は保ったまま差し替える
      this.winSeq++ // 曲全体が届いたので、まだ処理中の先行プレビューは使わない
      await player.load('processed', r.url, true)
      player.pa = pa
    } catch (e) {
      if (mine === this.seq) this.fail(e)
    } finally {
      this.busy--
      if (mine === this.seq) this.pending = null
    }
  }

  /**
   * 先行プレビュー(sec 秒の周辺の約30秒だけを先に処理した音)を作って再生に回す。sec は曲頭からの秒。
   * supersede は、新しいパラメーターでの最初の処理か(進行中の古い曲全体の処理を止める)。
   * 窓の外へシークしたときに同じ値のまま呼ぶ場合は false(曲全体の処理は続ける)。
   */
  private async renderWindow(p: project.Project, sec: number, supersede: boolean, mine: number) {
    const win = ++this.winSeq
    try {
      const w = await Go.RenderPreviewWindow(p, sec, supersede)
      // 空なのは追い越された印。曲全体が届いた後や、別の窓の要求があった後に届いたものも捨てる
      if (!w.url || mine !== this.seq || win !== this.winSeq) return
      await player.load('processed', w.url, true, { offset: w.startSec, total: w.totalSec, windowed: true })
    } catch (e) {
      if (mine === this.seq && win === this.winSeq) this.fail(e)
    }
  }

  private async fetchPASeries(r: main.PreviewResult): Promise<BandSeries | null> {
    if (!r.bandsUrl) return null
    try {
      const res = await fetch(r.bandsUrl)
      if (!res.ok) return null
      return parseBandSeries(await res.arrayBuffer(), r)
    } catch {
      return null
    }
  }

  private async renderOriginal() {
    const p = untrack(() => this.proj)
    if (!p || p.sources.length === 0) return
    const mine = ++this.origSeq
    try {
      const url = await Go.RenderOriginal($state.snapshot(p) as project.Project)
      if (!url || mine !== this.origSeq) return
      await player.load('original', url, true)
    } catch (e) {
      if (mine === this.origSeq) this.fail(e)
    }
  }
}

export const app = new AppState()

// 開発時のみ: ブラウザのコンソールや自動テストからストアを触れるようにする(本番ビルドには入らない)
if (import.meta.env.DEV) {
  const w = window as unknown as { __app: AppState; __player: typeof player }
  w.__app = app
  w.__player = player
}
