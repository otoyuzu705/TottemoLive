import test from 'node:test'
import assert from 'node:assert/strict'
import {
  DEFAULT_DISTANCE_ROLLOFF,
  DEFAULT_SAMPLE_RATE,
  DEFAULT_SUB_CROSSOVER_HZ,
  MAX_SUBS,
  SPEED_OF_SOUND,
  STAGE_DEPTH,
  SUB_DELAY_MAX,
  buildSubPreset,
  canAddSub,
  cardioidDelayMs,
  clampSubCoordX,
  clampSubCoordY,
  clampSubCoordZ,
  clampSubDelay,
  clampSubGain,
  computeSubCommonDelay,
  createAddedSub,
  isSubPhysical,
  isSubPhysicalOnlyPath,
  nextSubId,
  subAlignmentOf,
  subDelayOf,
  subGainOf,
  subModelOf,
  subModeMixOf,
  subPolarityOf,
  subReflectionMixOf,
} from './subArray.ts'

test('sub normalization defaults handle missing/empty legacy values', () => {
  assert.equal(subModelOf(undefined), 'classic')
  assert.equal(subModelOf({ model: '' }), 'classic')
  assert.equal(subModelOf({ model: 'physical' }), 'physical')
  assert.equal(isSubPhysical({ model: 'classic' }), false)
  assert.equal(isSubPhysical({ model: 'physical' }), true)

  assert.equal(subAlignmentOf(undefined), 'foh')
  assert.equal(subAlignmentOf({ alignment: 'manual' }), 'manual')

  assert.equal(subReflectionMixOf(undefined), 0.35)
  assert.equal(subReflectionMixOf({ reflectionMix: 2 }), 1)
  assert.equal(subModeMixOf(undefined), 0.2)
  assert.equal(subModeMixOf({ modeMix: -1 }), 0)

  assert.equal(subPolarityOf(undefined), 'normal')
  assert.equal(subPolarityOf({ subPolarity: '' }), 'normal')
  assert.equal(subPolarityOf({ subPolarity: 'inverted' }), 'inverted')

  assert.equal(subDelayOf(undefined), 0)
  assert.equal(subDelayOf({ subDelayMs: 99 }), 50)
  assert.equal(subDelayOf({ subDelayMs: -5 }), 0)

  assert.equal(subGainOf(undefined), 0)
  assert.equal(subGainOf({ subGainDb: 20 }), 12)
  assert.equal(subGainOf({ subGainDb: -40 }), -24)

  assert.equal(isSubPhysicalOnlyPath('sub.reflectionMix'), true)
  assert.equal(isSubPhysicalOnlyPath('sub.modeMix'), true)
  assert.equal(isSubPhysicalOnlyPath('sub.alignment'), true)
  assert.equal(isSubPhysicalOnlyPath('sub.levelDb'), false)
  assert.equal(isSubPhysicalOnlyPath('sub.model'), false)
})

test('cardioid preset puts front y > rear y, inverts rear polarity, sets delay = dist/343s, and manual alignment', () => {
  for (const [w, d] of [
    [5, 6],
    [10, 12],
    [24, 30],
    [80, 70],
  ]) {
    const res = buildSubPreset('cardioid', w, d)
    assert.equal(res.alignment, 'manual')
    assert.ok(res.subs.length >= 2 && res.subs.length <= MAX_SUBS)
    assert.equal(res.subs.length % 2, 0)

    for (let i = 0; i < res.subs.length; i += 2) {
      const front = res.subs[i]
      const rear = res.subs[i + 1]
      assert.equal(front.x, rear.x)
      assert.ok(front.y > rear.y, `front.y (${front.y}) must exceed rear.y (${rear.y})`)
      assert.equal(front.subPolarity, 'normal')
      assert.equal(front.subDelayMs, 0)
      assert.equal(rear.subPolarity, 'inverted')
      const expectedMs = ((front.y - rear.y) / SPEED_OF_SOUND) * 1000
      assert.ok(Math.abs((rear.subDelayMs ?? 0) - expectedMs) < 0.02)
      assert.ok(front.x >= -w / 2 && front.x <= w / 2)
      assert.ok(rear.y >= -STAGE_DEPTH && front.y <= d)
    }
  }
  assert.equal(cardioidDelayMs(0, -1.2), 3.5)
})

test('lr, center, and line presets fit both small and large venues within max 8 units', () => {
  for (const [w, d] of [
    [4, 5],
    [8, 10],
    [20, 25],
    [80, 70],
  ]) {
    for (const preset of ['lr', 'center', 'line'] as const) {
      const res = buildSubPreset(preset, w, d)
      assert.equal(res.alignment, 'foh')
      assert.ok(res.subs.length >= 1 && res.subs.length <= MAX_SUBS)
      for (const s of res.subs) {
        assert.ok(s.x >= -w / 2 && s.x <= w / 2, `${preset} x out of bounds for w=${w}: ${s.x}`)
        assert.ok(s.y >= -STAGE_DEPTH && s.y <= d, `${preset} y out of bounds for d=${d}: ${s.y}`)
        assert.equal(s.subPolarity, 'normal')
        assert.equal(s.subDelayMs, 0)
        assert.equal(s.subGainDb, 0)
      }
    }
  }

  const smallLine = buildSubPreset('line', 5, 6)
  assert.equal(smallLine.subs.length, 2)
  const midLine = buildSubPreset('line', 18, 20)
  assert.equal(midLine.subs.length, 6)
  const largeLine = buildSubPreset('line', 60, 50)
  assert.equal(largeLine.subs.length, 8)
})

test('add/id/clamp helpers enforce max 8 subs and value bounds', () => {
  const subs = buildSubPreset('lr', 10, 12).subs
  assert.equal(canAddSub(subs), true)
  const added = createAddedSub(subs, 10)
  assert.equal(added.id, 'SUB-1')
  assert.ok(added.x >= -5 && added.x <= 5)

  assert.equal(nextSubId([{ id: 'SUB-1' }, { id: 'SUB-3' }]), 'SUB-2')
  assert.equal(canAddSub(new Array(MAX_SUBS).fill({})), false)

  assert.equal(clampSubDelay(-1), 0)
  assert.equal(clampSubDelay(55), 50)
  assert.equal(clampSubGain(-30), -24)
  assert.equal(clampSubGain(20), 12)
  assert.equal(clampSubCoordX(100, 20), 10)
  assert.equal(clampSubCoordX(-100, 20), -10)
  assert.equal(clampSubCoordY(-10, 30), -STAGE_DEPTH)
  assert.equal(clampSubCoordY(50, 30), 30)
  assert.equal(clampSubCoordZ(0, 10), 0.1)
  assert.equal(clampSubCoordZ(20, 10), 10)
})

const STANDARD_VENUES = [
  { id: 'club', widthM: 8, depthM: 10, mains: [{ x: -2, y: 0, z: 2 }, { x: 2, y: 0, z: 2 }] },
  { id: 'livehouse', widthM: 12, depthM: 14, mains: [{ x: -3, y: 0, z: 2.5 }, { x: 3, y: 0, z: 2.5 }] },
  { id: 'hall', widthM: 30, depthM: 40, mains: [{ x: -7, y: 0, z: 6 }, { x: 7, y: 0, z: 6 }] },
  { id: 'arena', widthM: 80, depthM: 70, mains: [{ x: -12, y: 0, z: 8 }, { x: 12, y: 0, z: 8 }] },
  { id: 'outdoor', widthM: 100, depthM: 120, mains: [{ x: -10, y: 0, z: 6 }, { x: 10, y: 0, z: 6 }] },
  { id: 'dome', widthM: 120, depthM: 100, mains: [{ x: -18, y: 0, z: 14 }, { x: 18, y: 0, z: 14 }] },
] as const

function independentPhaseAndDrop(
  mains: readonly { x: number; y: number; z: number }[],
  subs: readonly { x: number; y: number; z: number; subDelayMs?: number; subPolarity?: string; subGainDb?: number }[],
  depthM: number,
  hz: number,
  rolloff = DEFAULT_DISTANCE_ROLLOFF,
  sampleRate = DEFAULT_SAMPLE_RATE,
) {
  const ref = { x: 0, y: depthM / 2, z: 1.2 }
  const omega = (2 * Math.PI * hz) / sampleRate
  const gain = (d: number) => Math.min(Math.pow(10 / Math.max(d, 1e-3), rolloff), 4)
  let mRe = 0
  let mIm = 0
  for (const m of mains) {
    const d = Math.hypot(m.x - ref.x, m.y - ref.y, m.z - ref.z)
    const g = gain(d)
    const samp = Math.round((d / SPEED_OF_SOUND) * sampleRate)
    mRe += g * Math.cos(-omega * samp)
    mIm += g * Math.sin(-omega * samp)
  }
  let sRe = 0
  let sIm = 0
  for (const s of subs) {
    const d = Math.hypot(s.x - ref.x, s.y - ref.y, s.z - ref.z)
    const pol = s.subPolarity === 'inverted' ? -1 : 1
    const g = pol * Math.pow(10, (s.subGainDb ?? 0) / 20) * gain(d)
    const samp = Math.round((d / SPEED_OF_SOUND) * sampleRate) + Math.round((s.subDelayMs ?? 0) * 1e-3 * sampleRate)
    sRe += g * Math.cos(-omega * samp)
    sIm += g * Math.sin(-omega * samp)
  }
  const twoPi = Math.PI * 2
  let diff = (Math.atan2(sIm, sRe) - Math.atan2(mIm, mRe) + Math.PI) % twoPi
  if (diff < 0) diff += twoPi
  diff -= Math.PI
  const equalAmpDropDb = Math.max(0, -20 * Math.log10(Math.max(Math.abs(Math.cos(diff / 2)), 1e-12)))
  return { phaseDiffDeg: (diff * 180) / Math.PI, equalAmpDropDb }
}

test('cardioid common delay aligns 90 Hz < 0.4 dB equal-amp drop across all standard venues and preserves rear cancellation', () => {
  for (const v of STANDARD_VENUES) {
    const unaligned = buildSubPreset('cardioid', v.widthM, v.depthM)
    const aligned = buildSubPreset('cardioid', v.widthM, v.depthM, {
      mains: v.mains,
      crossoverHz: DEFAULT_SUB_CROSSOVER_HZ,
      distanceRolloff: DEFAULT_DISTANCE_ROLLOFF,
      sampleRate: DEFAULT_SAMPLE_RATE,
    })
    assert.equal(aligned.alignment, 'manual')
    assert.equal(aligned.guarded, undefined, `${v.id} should not trigger guard`)
    assert.equal(aligned.capped, false, `${v.id} should not hit 50ms cap`)
    assert.ok((aligned.commonDelayMs ?? -1) >= 0 && (aligned.commonDelayMs ?? 999) <= SUB_DELAY_MAX)

    const before = independentPhaseAndDrop(v.mains, unaligned.subs, v.depthM, 90)
    const after = independentPhaseAndDrop(v.mains, aligned.subs, v.depthM, 90)
    assert.ok(after.equalAmpDropDb < 0.4, `${v.id} 90Hz drop ${after.equalAmpDropDb} dB must be < 0.4 dB`)

    // Verify inter-sub delay difference (cardioid effect) is exactly preserved and within [0, 50]
    for (let i = 0; i < aligned.subs.length; i += 2) {
      const f = aligned.subs[i]
      const r = aligned.subs[i + 1]
      const uf = unaligned.subs[i]
      const ur = unaligned.subs[i + 1]
      assert.ok((f.subDelayMs ?? 0) >= 0 && (f.subDelayMs ?? 0) <= SUB_DELAY_MAX)
      assert.ok((r.subDelayMs ?? 0) >= 0 && (r.subDelayMs ?? 0) <= SUB_DELAY_MAX)
      const diffAligned = (r.subDelayMs ?? 0) - (f.subDelayMs ?? 0)
      const diffUnaligned = (ur.subDelayMs ?? 0) - (uf.subDelayMs ?? 0)
      assert.ok(Math.abs(diffAligned - diffUnaligned) < 1e-6, `${v.id} delay diff changed`)
    }

    // Verify arena specifically fixes the ~3.3 dB equal-amp drop
    if (v.id === 'arena') {
      assert.ok(
        before.equalAmpDropDb >= 3.1 && before.equalAmpDropDb <= 3.5,
        `arena before drop expected ~3.3 dB, got ${before.equalAmpDropDb}`,
      )
      assert.ok(Math.abs(before.phaseDiffDeg) > 85, `arena before phase expected > 85 deg, got ${before.phaseDiffDeg}`)
      assert.ok((aligned.commonDelayMs ?? 0) > 0)
      assert.ok(after.equalAmpDropDb < 0.05)
    }

    // Verify dome also drops below 0.4 dB (was > 0.4 dB unaligned)
    if (v.id === 'dome') {
      assert.ok(before.equalAmpDropDb > 0.4, `dome before drop expected > 0.4 dB, got ${before.equalAmpDropDb}`)
      assert.ok(after.equalAmpDropDb < 0.05)
    }
  }
})

test('cardioid common delay tracks custom crossover, main coordinates, distance rolloff, and sample rate', () => {
  const mainsNear = [{ x: -6, y: 2, z: 3 }, { x: 6, y: 2, z: 3 }]
  const mainsFar = [{ x: -12, y: -6, z: 12 }, { x: 12, y: -6, z: 12 }]
  const r60 = buildSubPreset('cardioid', 80, 70, { mains: mainsFar, crossoverHz: 60, distanceRolloff: 0.8 })
  const r120 = buildSubPreset('cardioid', 80, 70, { mains: mainsFar, crossoverHz: 120, distanceRolloff: 0.8 })
  const rNear = buildSubPreset('cardioid', 80, 70, { mains: mainsNear, crossoverHz: 90, distanceRolloff: 0.55 })
  const rFar = buildSubPreset('cardioid', 80, 70, { mains: mainsFar, crossoverHz: 90, distanceRolloff: 0.55 })

  assert.ok(independentPhaseAndDrop(mainsFar, r60.subs, 70, 60, 0.8).equalAmpDropDb < 0.4)
  assert.ok(independentPhaseAndDrop(mainsFar, r120.subs, 70, 120, 0.8).equalAmpDropDb < 0.4)
  assert.ok(independentPhaseAndDrop(mainsNear, rNear.subs, 70, 90, 0.55).equalAmpDropDb < 0.4)
  assert.ok(independentPhaseAndDrop(mainsFar, rFar.subs, 70, 90, 0.55).equalAmpDropDb < 0.4)
  assert.notEqual(rNear.commonDelayMs, rFar.commonDelayMs)

  // Distance rolloff changes weighting of asymmetric distances -> changes alignment
  const asymMains = [{ x: -2, y: 0, z: 1.2 }, { x: -2, y: -2, z: 1.2 }]
  const baseSubs = buildSubPreset('cardioid', 12, 14).subs
  const roll0 = computeSubCommonDelay(baseSubs, 14, { mains: asymMains, crossoverHz: 90, distanceRolloff: 0 })
  const roll15 = computeSubCommonDelay(baseSubs, 14, { mains: asymMains, crossoverHz: 90, distanceRolloff: 1.5 })
  assert.notEqual(roll0.commonDelayMs, roll15.commonDelayMs)

  // Sample-rate rounding changes phase sum slightly at coarse rates
  const sr48k = buildSubPreset('cardioid', 80, 70, { mains: STANDARD_VENUES[3].mains, crossoverHz: 90, sampleRate: 48000 })
  const sr8k = buildSubPreset('cardioid', 80, 70, { mains: STANDARD_VENUES[3].mains, crossoverHz: 90, sampleRate: 8000 })
  assert.ok(independentPhaseAndDrop(STANDARD_VENUES[3].mains, sr48k.subs, 70, 90, 0.55, 48000).equalAmpDropDb < 0.4)
  assert.ok(independentPhaseAndDrop(STANDARD_VENUES[3].mains, sr8k.subs, 70, 90, 0.55, 8000).equalAmpDropDb < 0.4)
})

test('cardioid common delay handles negative raw delay skip/wrap and selects non-negative period near mean arrival diff', () => {
  // Subs placed farther from FOH than mains -> meanDiffMs < 0
  const nearMains = [{ x: 0, y: 5, z: 1.2 }]
  // Small negative phase diff (< 15 deg) -> skip wrapping, return 0 ms
  const smallNegSubs = [{ id: 'S', x: 0, y: 5 - (SPEED_OF_SOUND / 90) * (10 / 360), z: 1.2, subDelayMs: 0, subPolarity: 'normal', subGainDb: 0 }]
  const skip = computeSubCommonDelay(smallNegSubs, 20, { mains: nearMains, crossoverHz: 90, distanceRolloff: 0 })
  assert.equal(skip.commonDelayMs, 0)
  assert.equal(skip.capped, false)

  // Larger negative phase diff (>= 15 deg) with meanDiffMs < 0 -> wrap to smallest non-negative solution
  const wrapSubs = [{ id: 'S', x: 0, y: 5 - (SPEED_OF_SOUND / 90) * (60 / 360), z: 1.2, subDelayMs: 0, subPolarity: 'normal', subGainDb: 0 }]
  const wrapped = computeSubCommonDelay(wrapSubs, 20, { mains: nearMains, crossoverHz: 90, distanceRolloff: 0 })
  assert.ok(wrapped.commonDelayMs > 0 && wrapped.commonDelayMs < 1000 / 90)
  assert.equal(wrapped.capped, false)
  const wrappedAligned = wrapSubs.map((s) => ({ ...s, subDelayMs: wrapped.commonDelayMs }))
  assert.ok(independentPhaseAndDrop(nearMains, wrappedAligned, 20, 90, 0).equalAmpDropDb < 0.05)

  // Sub closer than main by > 1 period -> picks non-negative period nearest mean arrival difference
  const distMs = 18
  const farMains = [{ x: 0, y: 10 - (SPEED_OF_SOUND * distMs) / 1000, z: 1.2 }]
  const closeSubs = [{ id: 'S', x: 0, y: 10, z: 1.2, subDelayMs: 0, subPolarity: 'normal', subGainDb: 0 }]
  const multiPeriod = computeSubCommonDelay(closeSubs, 40, { mains: farMains, crossoverHz: 90, distanceRolloff: 0 })
  assert.ok(Math.abs(multiPeriod.commonDelayMs - distMs) < 0.1, `expected ~${distMs} ms, got ${multiPeriod.commonDelayMs}`)
  assert.equal(multiPeriod.capped, false)
})

test('cardioid common delay enforces 50ms cap without collapsing inter-sub delay difference', () => {
  // Mains placed far behind stage so ideal delay exceeds 50 ms
  const farBehindMains = [{ x: -12, y: -30, z: 8 }, { x: 12, y: -30, z: 8 }]
  const res = buildSubPreset('cardioid', 80, 70, {
    mains: farBehindMains,
    crossoverHz: 90,
    distanceRolloff: 0.55,
  })
  assert.equal(res.capped, true)
  assert.ok((res.commonDelayMs ?? -1) >= 0 && (res.commonDelayMs ?? 999) <= SUB_DELAY_MAX)
  for (const s of res.subs) {
    assert.ok((s.subDelayMs ?? 0) >= 0 && (s.subDelayMs ?? 0) <= SUB_DELAY_MAX)
  }
  const diff = (res.subs[1].subDelayMs ?? 0) - (res.subs[0].subDelayMs ?? 0)
  assert.ok(Math.abs(diff - (res.rearDelayMs ?? 0)) < 1e-6)

  // Subs already near 50 ms max delay leave limited headroom
  const highBaseSubs = [
    { id: 'F', x: 0, y: 0, z: 0.5, subDelayMs: 45, subPolarity: 'normal', subGainDb: 0 },
    { id: 'R', x: 0, y: -1.2, z: 0.5, subDelayMs: 48.5, subPolarity: 'inverted', subGainDb: 0 },
  ]
  const tight = computeSubCommonDelay(highBaseSubs, 70, {
    mains: farBehindMains,
    crossoverHz: 90,
    distanceRolloff: 0.55,
  })
  assert.equal(tight.capped, true)
  assert.ok(tight.commonDelayMs >= 0 && tight.commonDelayMs <= 1.5)

  // Subs already at 50 ms get 0 ms added
  const atCapSubs = [
    { id: 'F', x: 0, y: 0, z: 0.5, subDelayMs: 46.5, subPolarity: 'normal', subGainDb: 0 },
    { id: 'R', x: 0, y: -1.2, z: 0.5, subDelayMs: 50, subPolarity: 'inverted', subGainDb: 0 },
  ]
  const capped = computeSubCommonDelay(atCapSubs, 70, {
    mains: farBehindMains,
    crossoverHz: 90,
    distanceRolloff: 0.55,
  })
  assert.equal(capped.commonDelayMs, 0)
  assert.equal(capped.capped, true)
})

test('cardioid common delay guards cancellation and missing speakers', () => {
  const mains = [{ x: -5, y: 0, z: 5 }, { x: 5, y: 0, z: 5 }]
  // Identical positions, opposite polarity, equal delay/gain => exact sub cancellation
  const cancelledSubs = [
    { id: 'F', x: 0, y: 0, z: 0.5, subDelayMs: 0, subPolarity: 'normal', subGainDb: 0 },
    { id: 'R', x: 0, y: 0, z: 0.5, subDelayMs: 0, subPolarity: 'inverted', subGainDb: 0 },
  ]
  const cSub = computeSubCommonDelay(cancelledSubs, 20, { mains, crossoverHz: 90, distanceRolloff: 0.55 })
  assert.equal(cSub.guarded, 'cancelled')
  assert.equal(cSub.commonDelayMs, 0)

  // Two mains separated by half a wavelength at 90 Hz with rolloff=0 => exact main cancellation
  const halfWave = SPEED_OF_SOUND / (2 * 90)
  const cancelledMains = [{ x: 0, y: 0, z: 1.2 }, { x: 0, y: halfWave, z: 1.2 }]
  const cMain = computeSubCommonDelay(
    [{ id: 'F', x: 0, y: 0, z: 0.5, subDelayMs: 0, subPolarity: 'normal', subGainDb: 0 }],
    20,
    { mains: cancelledMains, crossoverHz: 90, distanceRolloff: 0 },
  )
  assert.equal(cMain.guarded, 'cancelled')
  assert.equal(cMain.commonDelayMs, 0)

  // Missing mains / missing subs
  const noMains = buildSubPreset('cardioid', 80, 70, { mains: [] })
  assert.equal(noMains.guarded, 'no-mains')
  assert.equal(noMains.commonDelayMs, 0)

  const noSubs = computeSubCommonDelay([], 70, { mains })
  assert.equal(noSubs.guarded, 'no-subs')
  assert.equal(noSubs.commonDelayMs, 0)
})
