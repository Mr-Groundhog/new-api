/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.
*/

import { describe, expect, it } from 'vitest'

import { GAME_KEY_COIN_CAPTURE } from '@/features/games/types'

import {
  CoinCaptureGame,
  type GameView,
  type ServerGame,
} from '../game'

function state(overrides: Partial<ServerGame> = {}): ServerGame {
  return {
    randomState: 0x6d2b79f5,
    player: { x: 450, y: 270, tx: 600, ty: 270, r: 12, inv: 0 },
    coins: [],
    items: [],
    patrols: [],
    score: 0,
    coinsCollected: 0,
    elapsedMs: 0,
    combo: 0,
    comboUntil: 0,
    magnetT: 0,
    smokeT: 0,
    multT: 0,
    caughtT: 0,
    notice: '',
    noticeT: 0,
    noticePoints: 0,
    spawnAt: 1_000_000,
    itemAt: 1_000_000,
    ...overrides,
  }
}

function view(game: ServerGame): GameView {
  return {
    round: {
      round_id: 'round-1',
      game_day: '2026-12-19',
      game_key: GAME_KEY_COIN_CAPTURE,
      display_name: 'Player',
      status: 1,
      score: 0,
      reward_cents: 0,
      quota: 0,
      sequence: 0,
      started_at: 1_000,
      settled_at: 0,
      top_up_id: 0,
    },
    game,
    server_time: 1_000,
    reward_amount: '0.00',
    games: [GAME_KEY_COIN_CAPTURE],
  }
}

describe('CoinCaptureGame scoring', () => {
  it('doubles the combo multiplier while the multiplier gem is active', () => {
    const game = new CoinCaptureGame()
    game.apply(view(state({ combo: 20, multT: 6 })), 1_000)
    expect(game.snapshot().multiplier).toBe(6)
  })

  it('awards base points for normal and gold coins', () => {
    const game = new CoinCaptureGame()
    game.apply(
      view(
        state({
          coins: [
            { x: 470, y: 270, value: 1, r: 9, phase: 0, alive: true },
            { x: 465, y: 270, value: 3, r: 12, phase: 0, alive: true },
          ],
        })
      ),
      1_000
    )
    game.predict(1_020, { x: 600, y: 270 })
    expect(game.snapshot().score).toBe(60)
  })
})
