import { describe, expect, it } from 'vitest';

import { oneMonthFrom } from '@/lib/clients/expiry';

describe('oneMonthFrom', () => {
  it('adds one calendar month and keeps the time of day', () => {
    const january31 = new Date(2025, 0, 31, 12, 34, 56, 789);
    expect(oneMonthFrom(january31)).toBe(new Date(2025, 1, 28, 12, 34, 56, 789).getTime());
  });

  it('clamps a leap-year January to February 29', () => {
    const january31 = new Date(2024, 0, 31, 8, 15);
    expect(oneMonthFrom(january31)).toBe(new Date(2024, 1, 29, 8, 15).getTime());
  });
});
