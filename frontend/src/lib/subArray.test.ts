import test from 'node:test'
import assert from 'node:assert/strict'
import {
  MAX_SUBS,
  SPEED_OF_SOUND,
  STAGE_DEPTH,
  buildSubPreset,
  canAddSub,
  cardioidDelayMs,
  clampSubCoordX,
  clampSubCoordY,
  clampSubCoordZ,
  clampSubDelay,
  clampSubGain,
  createAddedSub,
  isSubPhysical,
  isSubPhysicalOnlyPath,
  nextSubId,
  subAlignmentOf,
  subDelayOf,
  subGainOf,
  subModelOf,
  subSetupDefaultFor,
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

test('音響モデルと時間合わせの既定値は、今のサブの並びに合わせる', () => {
  const manual = { model: 'physical', alignment: 'manual' }
  const auto = { model: 'classic', alignment: 'foh' }
  assert.deepEqual(subSetupDefaultFor(buildSubPreset('cardioid', 30, 40).subs), manual)
  for (const id of ['lr', 'center', 'line'] as const) {
    assert.deepEqual(subSetupDefaultFor(buildSubPreset(id, 30, 40).subs), auto)
  }
  assert.deepEqual(subSetupDefaultFor([{}, {}]), auto)
  assert.deepEqual(subSetupDefaultFor([{ subGainDb: -3 }]), manual)
  assert.deepEqual(subSetupDefaultFor(undefined), auto)
})
