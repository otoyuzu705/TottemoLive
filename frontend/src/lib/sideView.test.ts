import test from 'node:test'
import assert from 'node:assert/strict'
import { groupSideSpeakers, stepSideListener, stepSideSpeakerZ, venueMaxZ } from './sideView.ts'

test('venueMaxZ returns ceiling height when enclosed and 40 m when outdoor', () => {
  assert.equal(venueMaxZ(12), 12)
  assert.equal(venueMaxZ(25), 25)
  assert.equal(venueMaxZ(60), 60)
  assert.equal(venueMaxZ(0), 40)
  assert.equal(venueMaxZ(-5), 40)
  assert.equal(venueMaxZ(null), 40)
  assert.equal(venueMaxZ(undefined), 40)
})

test('groupSideSpeakers groups overlapping L/R and splits when moved apart', () => {
  const same = groupSideSpeakers([
    { id: 'L', y: 0, z: 8 },
    { id: 'R', y: 0, z: 8 },
  ])
  assert.equal(same.length, 1)
  assert.equal(same[0].key, 'L')
  assert.equal(same[0].names, 'L/R')
  assert.equal(same[0].label, 'L/R 8.0m')
  assert.deepEqual(same[0].indices, [0, 1])

  const split = groupSideSpeakers([
    { id: 'L', y: 0, z: 8 },
    { id: 'R', y: 0, z: 9 },
  ])
  assert.equal(split.length, 2)
  assert.equal(split[0].names, 'L')
  assert.equal(split[1].names, 'R')
  assert.deepEqual(split[0].indices, [0])
  assert.deepEqual(split[1].indices, [1])
})

test('stepSideSpeakerZ handles arrow keys, shift, and bounds', () => {
  assert.equal(stepSideSpeakerZ(8, 'ArrowUp', false, 25), 8.5)
  assert.equal(stepSideSpeakerZ(8, 'ArrowDown', false, 25), 7.5)
  assert.equal(stepSideSpeakerZ(8, 'ArrowUp', true, 25), 10)
  assert.equal(stepSideSpeakerZ(24.5, 'ArrowUp', true, 25), 25)
  assert.equal(stepSideSpeakerZ(0.5, 'ArrowDown', false, 25), 0.5)
  assert.equal(stepSideSpeakerZ(8, 'ArrowLeft', false, 25), null)
})

test('stepSideListener handles 2D arrow keys, shift, and bounds', () => {
  assert.deepEqual(stepSideListener(19, 1.2, 'ArrowUp', false, 70, 25), { y: 19, z: 1.3 })
  assert.deepEqual(stepSideListener(19, 1.2, 'ArrowDown', true, 70, 25), { y: 19, z: 0.7 })
  assert.deepEqual(stepSideListener(19, 1.2, 'ArrowRight', false, 70, 25), { y: 19.5, z: 1.2 })
  assert.deepEqual(stepSideListener(19, 1.2, 'ArrowLeft', true, 70, 25), { y: 14, z: 1.2 })
  assert.deepEqual(stepSideListener(0, 0.4, 'ArrowLeft', false, 70, 25), { y: 0, z: 0.4 })
  assert.deepEqual(stepSideListener(70, 25, 'ArrowUp', false, 70, 25), { y: 70, z: 25 })
  assert.equal(stepSideListener(19, 1.2, 'Enter', false, 70, 25), null)
})
