import test from 'node:test'
import assert from 'node:assert/strict'
import {
  FILL_SHAPE_H_UNITS,
  FILL_SHAPE_W_UNITS,
  computeFillHandleLayouts,
  groupSideFills,
  sideFillDisplayY,
  stepFillSideZ,
  stepFillTop,
} from './fillHandles.ts'

test('computeFillHandleLayouts keeps separated fills at exact coordinates and offsets crowded fills inside bounds', () => {
  const bounds = { minX: -12, maxX: 12, minY: -8, maxY: 16 }
  const separated = computeFillHandleLayouts(
    [
      { x: -5, y: 0 },
      { x: 5, y: 0 },
    ],
    [{ x: -10, y: 0 }],
    [{ x: -7, y: 2 }],
    1,
    bounds,
  )
  assert.equal(separated[0].crowded, false)
  assert.equal(separated[1].crowded, false)
  assert.equal(separated[0].hx, -5)
  assert.equal(separated[1].hx, 5)

  // Overlapping fills near left/top edge stay within bounds and separate their handles
  const crowded = computeFillHandleLayouts(
    [
      { x: -11.5, y: 0 },
      { x: -11.5, y: 0 },
      { x: 0, y: 0 },
    ],
    [{ x: 0, y: 0 }],
    [],
    1,
    bounds,
  )
  assert.equal(crowded[0].crowded, true)
  assert.equal(crowded[1].crowded, true)
  assert.equal(crowded[2].crowded, true)
  for (const c of crowded) {
    assert.ok(c.hx - FILL_SHAPE_W_UNITS / 2 >= bounds.minX - 1e-9)
    assert.ok(c.hx + FILL_SHAPE_W_UNITS / 2 <= bounds.maxX + 1e-9)
    assert.ok(c.hy - FILL_SHAPE_H_UNITS / 2 >= bounds.minY - 1e-9)
    assert.ok(c.hy + FILL_SHAPE_H_UNITS / 2 <= bounds.maxY + 1e-9)
  }
  assert.ok(Math.hypot(crowded[0].hx - crowded[1].hx, crowded[0].hy - crowded[1].hy) > 1.0)
})

test('groupSideFills groups front fills with matching y and z', () => {
  const groups = groupSideFills([
    { id: 'FF1', y: 0, z: 1.4 },
    { id: 'FF2', y: 0, z: 1.4 },
    { id: 'FF3', y: 2, z: 1.4 },
  ])
  assert.equal(groups.length, 2)
  assert.deepEqual(groups[0].indices, [0, 1])
  assert.equal(groups[0].label, 'FF×2 1.4m')
  assert.deepEqual(groups[1].indices, [2])
  assert.equal(groups[1].label, 'FF3 1.4m')
})

test('stepFillTop and stepFillSideZ clamp properly and support Shift', () => {
  assert.deepEqual(stepFillTop(0, 0, 'ArrowRight', false, 80, 70), { x: 0.5, y: 0 })
  assert.deepEqual(stepFillTop(0, 0, 'ArrowUp', true, 80, 70), { x: 0, y: -5 })
  assert.deepEqual(stepFillTop(-40, -6, 'ArrowLeft', true, 80, 70), { x: -40, y: -6 })
  assert.deepEqual(stepFillTop(40, 70, 'ArrowDown', true, 80, 70), { x: 40, y: 70 })
  assert.equal(stepFillTop(0, 0, 'Enter', false, 80, 70), null)

  assert.equal(stepFillSideZ(1.4, 'ArrowUp', false, 25), 1.5)
  assert.equal(stepFillSideZ(1.4, 'ArrowDown', true, 25), 0.4)
  assert.equal(stepFillSideZ(0.05, 'ArrowDown', false, 25), 0)
  assert.equal(stepFillSideZ(24.5, 'ArrowUp', true, 25), 25)
  assert.equal(stepFillSideZ(1.4, 'ArrowLeft', false, 25), null)
})

test('side arrays get their own group and are drawn beside the main PA handle', () => {
  const groups = groupSideFills([
    { id: 'SL', kind: 'side', y: 0, z: 8 },
    { id: 'SR', kind: 'side', y: 0, z: 8 },
    { id: 'FF1', kind: 'front', y: 0, z: 8 },
  ])
  assert.deepEqual(groups.map((g) => g.indices), [[0, 1], [2]])
  assert.equal(groups[0].label, 'サイド×2 8.0m')
  assert.equal(sideFillDisplayY(0, 8, [{ y: 0, z: 8 }], 1), -2.8)
  assert.equal(sideFillDisplayY(0, 1.4, [{ y: 0, z: 8 }], 1), 0)
})
