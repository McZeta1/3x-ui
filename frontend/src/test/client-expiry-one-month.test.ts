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

import i18next from 'i18next';

import { INTERPOLATION } from '@/i18n/react';
import enUS from '../../../internal/web/translation/en-US.json';

describe('expiry confirmation copy', () => {
  it('interpolates the date with the panel single-brace syntax', async () => {
    const instance = i18next.createInstance();
    await instance.init({
      lng: 'en-US',
      resources: { 'en-US': { translation: enUS } },
      interpolation: INTERPOLATION,
      returnNull: false,
    });
    expect(instance.t('pages.clients.setExpiryConfirm', { date: '13.01.2027, 01:25' })).toBe(
      'Set the subscription expiry to 13.01.2027, 01:25 (one month from now)?',
    );
  });
});
