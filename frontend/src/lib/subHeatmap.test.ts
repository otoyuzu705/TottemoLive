import test from 'node:test'
import assert from 'node:assert/strict'
import {
  buildHeatmapKey,
  createDebouncedLatest,
  formatRelativeDb,
  heatmapColor,
  heatmapCssGradient,
  heatmapGridSize,
  heatmapZeroPercent,
  isSameHeatmapVenue,
  parseHeatmapHz,
  resolveHeatmapDisplay,
  sampleHeatmapDb,
  type HeatmapProjectLike,
  type HeatmapSnapshot,
} from './subHeatmap.ts'

test('heatmapColor maps low dB to cool blue and high dB to warm red smoothly', () => {
  const low = heatmapColor(-60)
  const mid = heatmapColor(-18)
  const high = heatmapColor(24)

  // Low is blue-dominant
  assert.ok(low[2] > low[0] && low[2] > low[1])
  // High is red-dominant
  assert.ok(high[0] > high[2] && high[0] > high[1])
  // Mid transitions smoothly
  assert.notDeepEqual(low, mid)
  assert.notDeepEqual(mid, high)

  // Clamps out-of-range inputs
  assert.deepEqual(heatmapColor(-100), low)
  assert.deepEqual(heatmapColor(80), high)

  // Legend gradient and 0 dB position match [-60, +24]
  assert.ok(heatmapCssGradient().startsWith('linear-gradient(90deg,'))
  assert.ok(Math.abs(heatmapZeroPercent() - (60 / 84) * 100) < 0.01)
})

test('heatmapGridSize preserves aspect ratio within bounds', () => {
  const wide = heatmapGridSize(80, 40, 44)
  assert.equal(wide.cols, 44)
  assert.equal(wide.rows, 22)

  const deep = heatmapGridSize(20, 60, 44)
  assert.equal(deep.rows, 44)
  assert.equal(deep.cols, 16)
})

test('sampleHeatmapDb performs row-major bilinear interpolation with inclusive endpoints', () => {
  // 2x2 grid:
  // y=0:  x=-5 -> -20, x=+5 -> 0
  // y=10: x=-5 -> -10, x=+5 -> +10
  const grid = [-20, 0, -10, 10]
  assert.equal(sampleHeatmapDb(grid, 2, 2, 10, 10, -5, 0), -20)
  assert.equal(sampleHeatmapDb(grid, 2, 2, 10, 10, 5, 0), 0)
  assert.equal(sampleHeatmapDb(grid, 2, 2, 10, 10, -5, 10), -10)
  assert.equal(sampleHeatmapDb(grid, 2, 2, 10, 10, 5, 10), 10)
  assert.equal(sampleHeatmapDb(grid, 2, 2, 10, 10, 0, 5), -5)
  // Clamps outside endpoints
  assert.equal(sampleHeatmapDb(grid, 2, 2, 10, 10, -100, -5), -20)
  assert.equal(sampleHeatmapDb(grid, 2, 2, 10, 10, 100, 50), 10)
  // Rejects mismatched lengths
  assert.equal(sampleHeatmapDb([0, 1], 2, 2, 10, 10, 0, 0), null)

  assert.equal(formatRelativeDb(null), '-- dB')
  assert.equal(formatRelativeDb(3.24), '+3.2 dB')
  assert.equal(formatRelativeDb(-12.56), '-12.6 dB')
  assert.equal(formatRelativeDb(0), '0.0 dB')
})

test('parseHeatmapHz defaults to 63 Hz when missing, empty, or invalid', () => {
  assert.equal(parseHeatmapHz(null), 63)
  assert.equal(parseHeatmapHz(undefined), 63)
  assert.equal(parseHeatmapHz(''), 63)
  assert.equal(parseHeatmapHz('   '), 63)
  assert.equal(parseHeatmapHz('abc'), 63)
  assert.equal(parseHeatmapHz('NaN'), 63)
  assert.equal(parseHeatmapHz('80'), 80)
  assert.equal(parseHeatmapHz('12.4'), 20)
  assert.equal(parseHeatmapHz('200'), 150)
  assert.equal(parseHeatmapHz('63.6'), 64)
})

test('buildHeatmapKey matches Go internal/venue/sub.go dependencies', () => {
  const base: HeatmapProjectLike = {
    venue: {
      preset: 'club',
      speakers: [
        { x: -2, y: 0, z: 2 },
        { x: 2, y: 0, z: 2 },
      ],
      subs: [{ id: 'SUB-L', x: -2, y: 0, z: 0.5, subDelayMs: 0, subPolarity: 'normal', subGainDb: 0 }],
    },
    listener: { x: 0, y: 8, z: 1.2 },
    sub: { enabled: 'on', model: 'classic', reflectionMix: 0.35, modeMix: 0.2, alignment: 'foh' },
    reverb: { ceilingHeightM: 3.5, wallMaterial: 'concrete', audienceDensity: 0.7, decayScale: 1.0 },
    spatial: { distanceRolloff: 1 },
  }
  const k0 = buildHeatmapKey(base, 63, 12, 15, 24, 30)

  // Always reacts to hz, enabled, sub count, model, sub position, listener z, distanceRolloff
  assert.notEqual(buildHeatmapKey(base, 80, 12, 15, 24, 30), k0)
  assert.notEqual(buildHeatmapKey({ ...base, sub: { ...base.sub, enabled: 'off' } }, 63, 12, 15, 24, 30), k0)
  assert.notEqual(buildHeatmapKey({ ...base, venue: { ...base.venue, subs: [] } }, 63, 12, 15, 24, 30), k0)
  assert.notEqual(buildHeatmapKey({ ...base, sub: { ...base.sub, model: 'physical' } }, 63, 12, 15, 24, 30), k0)
  assert.notEqual(buildHeatmapKey({ ...base, listener: { ...base.listener, z: 1.6 } }, 63, 12, 15, 24, 30), k0)
  assert.notEqual(buildHeatmapKey({ ...base, spatial: { distanceRolloff: 0.5 } }, 63, 12, 15, 24, 30), k0)
  assert.notEqual(
    buildHeatmapKey(
      { ...base, venue: { ...base.venue, subs: [{ ...base.venue.subs[0], x: -3 }] } },
      63,
      12,
      15,
      24,
      30,
    ),
    k0,
  )

  // FOH uses fixed reference (0, depth/2, 1.2), so listener x/y never change the key
  assert.equal(buildHeatmapKey({ ...base, listener: { ...base.listener, x: 2, y: 10 } }, 63, 12, 15, 24, 30), k0)

  // In classic mode, main PA position DOES affect FOH alignment
  assert.notEqual(
    buildHeatmapKey(
      {
        ...base,
        venue: {
          ...base.venue,
          speakers: [
            { x: -3, y: 0, z: 2 },
            { x: 2, y: 0, z: 2 },
          ],
        },
      },
      63,
      12,
      15,
      24,
      30,
    ),
    k0,
  )

  // In classic mode, physical-only fields do NOT change the key
  assert.equal(
    buildHeatmapKey(
      {
        ...base,
        reverb: { ceilingHeightM: 10, wallMaterial: 'wood', audienceDensity: 0.1, decayScale: 2.5 },
        sub: { ...base.sub, reflectionMix: 0.9, modeMix: 0.8 },
        venue: { ...base.venue, subs: [{ ...base.venue.subs[0], subDelayMs: 5, subPolarity: 'inverted', subGainDb: -6 }] },
      },
      63,
      12,
      15,
      24,
      30,
    ),
    k0,
  )

  // Physical + FOH: listener x/y STILL do not change key, while speakers, audienceDensity, decayScale, room, and per-sub fields DO
  const physFoh: HeatmapProjectLike = { ...base, sub: { ...base.sub, model: 'physical', alignment: 'foh' } }
  const kPhysFoh = buildHeatmapKey(physFoh, 63, 12, 15, 24, 30)
  assert.equal(buildHeatmapKey({ ...physFoh, listener: { ...physFoh.listener, x: 2, y: 3 } }, 63, 12, 15, 24, 30), kPhysFoh)
  assert.notEqual(
    buildHeatmapKey(
      { ...physFoh, venue: { ...physFoh.venue, speakers: [{ x: -4, y: 0, z: 2 }, { x: 2, y: 0, z: 2 }] } },
      63,
      12,
      15,
      24,
      30,
    ),
    kPhysFoh,
  )
  assert.notEqual(
    buildHeatmapKey({ ...physFoh, reverb: { ...physFoh.reverb, audienceDensity: 0.2 } }, 63, 12, 15, 24, 30),
    kPhysFoh,
  )
  assert.notEqual(
    buildHeatmapKey({ ...physFoh, reverb: { ...physFoh.reverb, decayScale: 1.8 } }, 63, 12, 15, 24, 30),
    kPhysFoh,
  )
  assert.notEqual(
    buildHeatmapKey({ ...physFoh, reverb: { ...physFoh.reverb, ceilingHeightM: 6 } }, 63, 12, 15, 24, 30),
    kPhysFoh,
  )
  assert.notEqual(
    buildHeatmapKey({ ...physFoh, reverb: { ...physFoh.reverb, wallMaterial: 'curtain' } }, 63, 12, 15, 24, 30),
    kPhysFoh,
  )
  assert.notEqual(
    buildHeatmapKey({ ...physFoh, sub: { ...physFoh.sub, reflectionMix: 0.8 } }, 63, 12, 15, 24, 30),
    kPhysFoh,
  )
  assert.notEqual(
    buildHeatmapKey({ ...physFoh, sub: { ...physFoh.sub, modeMix: 0.7 } }, 63, 12, 15, 24, 30),
    kPhysFoh,
  )
  assert.notEqual(
    buildHeatmapKey(
      { ...physFoh, venue: { ...physFoh.venue, subs: [{ ...physFoh.venue.subs[0], subDelayMs: 3.5 }] } },
      63,
      12,
      15,
      24,
      30,
    ),
    kPhysFoh,
  )
  assert.notEqual(
    buildHeatmapKey(
      { ...physFoh, venue: { ...physFoh.venue, subs: [{ ...physFoh.venue.subs[0], subPolarity: 'inverted' }] } },
      63,
      12,
      15,
      24,
      30,
    ),
    kPhysFoh,
  )
  assert.notEqual(
    buildHeatmapKey(
      { ...physFoh, venue: { ...physFoh.venue, subs: [{ ...physFoh.venue.subs[0], subGainDb: 3 }] } },
      63,
      12,
      15,
      24,
      30,
    ),
    kPhysFoh,
  )

  // Physical + manual: main PA speaker positions do NOT affect key
  const physManual: HeatmapProjectLike = { ...base, sub: { ...base.sub, model: 'physical', alignment: 'manual' } }
  const kPhysManual = buildHeatmapKey(physManual, 63, 12, 15, 24, 30)
  assert.equal(
    buildHeatmapKey(
      { ...physManual, venue: { ...physManual.venue, speakers: [{ x: -5, y: 1, z: 4 }, { x: 5, y: 1, z: 4 }] } },
      63,
      12,
      15,
      24,
      30,
    ),
    kPhysManual,
  )

  // decayScale clamps at 0.05 matching Go math.Max(p.Reverb.DecayScale, 0.05)
  assert.equal(
    buildHeatmapKey({ ...physFoh, reverb: { ...physFoh.reverb, decayScale: 0.01 } }, 63, 12, 15, 24, 30),
    buildHeatmapKey({ ...physFoh, reverb: { ...physFoh.reverb, decayScale: 0.05 } }, 63, 12, 15, 24, 30),
  )

  // Disabled state ignores parameter tweaks unrelated to output (-60 dB everywhere)
  const offA = buildHeatmapKey({ ...physFoh, sub: { ...physFoh.sub, enabled: 'off' } }, 63, 12, 15, 24, 30)
  const offB = buildHeatmapKey(
    {
      ...physFoh,
      sub: { ...physFoh.sub, enabled: 'off', reflectionMix: 1 },
      reverb: { ...physFoh.reverb, decayScale: 3 },
      venue: { ...physFoh.venue, speakers: [{ x: -9, y: 0, z: 5 }] },
    },
    63,
    12,
    15,
    24,
    30,
  )
  assert.equal(offA, offB)
})

test('createDebouncedLatest coalesces calls, discards stale responses, and stops on cancel', async () => {
  const timers = new Map<number, () => void>()
  let nextId = 1
  const scheduler = {
    set(fn: () => void) {
      const id = nextId++
      timers.set(id, fn)
      return id as unknown as ReturnType<typeof setTimeout>
    },
    clear(id: ReturnType<typeof setTimeout>) {
      timers.delete(id as unknown as number)
    },
  }
  const flushTimers = () => {
    const fns = [...timers.values()]
    timers.clear()
    for (const fn of fns) fn()
  }

  const resolvers: Array<{ val: string; resolve: (v: string) => void }> = []
  const started: string[] = []
  const results: string[] = []

  const ctrl = createDebouncedLatest<string, string>(
    120,
    (arg) =>
      new Promise<string>((resolve) => {
        resolvers.push({ val: arg, resolve })
      }),
    {
      onStart: () => started.push('start'),
      onResult: (r) => results.push(r),
    },
    scheduler,
  )

  // Debounce coalesces rapid updates into 1 call
  ctrl.schedule('a')
  ctrl.schedule('b')
  assert.equal(timers.size, 1)
  flushTimers()
  await Promise.resolve()
  assert.equal(resolvers.length, 1)
  assert.equal(resolvers[0].val, 'b')

  // Newer call starts while 'b' is still in flight; resolving 'b' later is discarded
  ctrl.schedule('c')
  flushTimers()
  await Promise.resolve()
  assert.equal(resolvers.length, 2)
  resolvers[1].resolve('res-c')
  await new Promise((r) => setTimeout(r, 0))
  resolvers[0].resolve('res-b')
  await new Promise((r) => setTimeout(r, 0))
  assert.deepEqual(results, ['res-c'])

  // Cancel while pending prevents call entirely
  ctrl.schedule('d')
  ctrl.cancel()
  assert.equal(timers.size, 0)
  flushTimers()
  assert.equal(resolvers.length, 2)

  // Cancel while in flight discards response
  ctrl.schedule('e')
  flushTimers()
  await Promise.resolve()
  ctrl.cancel()
  resolvers[2].resolve('res-e')
  await new Promise((r) => setTimeout(r, 0))
  assert.deepEqual(results, ['res-c'])
  assert.equal(started.length, 3)
})

test('resolveHeatmapDisplay keeps dimmed snapshot only for same venue shape, hides stale numbers, and clears on disable/error', () => {
  const snap: HeatmapSnapshot = {
    key: 'k1',
    presetId: 'arena',
    values: [0, -3, -6, -9],
    cols: 2,
    rows: 2,
    widthM: 80,
    depthM: 70,
    url: 'data:image/png;base64,aaa',
  }
  const arenaVenue = { presetId: 'arena', widthM: 80, depthM: 70 }

  // Same key & venue -> fresh visible, not stale
  const fresh = resolveHeatmapDisplay(snap, {
    enabled: true,
    unavailableReason: '',
    error: '',
    currentKey: 'k1',
    venue: arenaVenue,
  })
  assert.equal(fresh.visible, snap)
  assert.equal(fresh.fresh, snap)
  assert.equal(fresh.stale, false)

  // Dragging sub (key changed, same venue shape) -> old distribution kept dimmed, fresh/numeric hidden
  const dragging = resolveHeatmapDisplay(snap, {
    enabled: true,
    unavailableReason: '',
    error: '',
    currentKey: 'k2',
    venue: arenaVenue,
  })
  assert.equal(dragging.visible, snap)
  assert.equal(dragging.fresh, null)
  assert.equal(dragging.stale, true)

  // Venue preset changed -> cleared immediately
  assert.equal(isSameHeatmapVenue(snap, { presetId: 'club', widthM: 8, depthM: 10 }), false)
  const diffPreset = resolveHeatmapDisplay(snap, {
    enabled: true,
    unavailableReason: '',
    error: '',
    currentKey: 'k2',
    venue: { presetId: 'club', widthM: 8, depthM: 10 },
  })
  assert.deepEqual(diffPreset, { visible: null, fresh: null, stale: false })

  // Same preset id but changed dimensions -> cleared immediately
  const diffDims = resolveHeatmapDisplay(snap, {
    enabled: true,
    unavailableReason: '',
    error: '',
    currentKey: 'k2',
    venue: { presetId: 'arena', widthM: 60, depthM: 70 },
  })
  assert.deepEqual(diffDims, { visible: null, fresh: null, stale: false })

  // Disabled -> cleared
  const disabled = resolveHeatmapDisplay(snap, {
    enabled: false,
    unavailableReason: '',
    error: '',
    currentKey: 'k1',
    venue: arenaVenue,
  })
  assert.deepEqual(disabled, { visible: null, fresh: null, stale: false })

  // Unavailable (sub off / 0 subs) -> cleared
  const unavailable = resolveHeatmapDisplay(snap, {
    enabled: true,
    unavailableReason: 'サブがオフのため分布を表示できません',
    error: '',
    currentKey: '',
    venue: arenaVenue,
  })
  assert.deepEqual(unavailable, { visible: null, fresh: null, stale: false })

  // Error -> cleared
  const errored = resolveHeatmapDisplay(snap, {
    enabled: true,
    unavailableReason: '',
    error: 'failed',
    currentKey: 'k2',
    venue: arenaVenue,
  })
  assert.deepEqual(errored, { visible: null, fresh: null, stale: false })
})
