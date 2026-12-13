import { describe, expect, it } from 'vitest';

import { whitelistSelection } from '@/lib/clients/whitelist';

describe('whitelistSelection', () => {
  const profiles = [{ id: 4 }, { id: 7 }];

  it('enables every available profile together', () => {
    expect(whitelistSelection(true, profiles)).toEqual([4, 7]);
  });

  it('disables the whole whitelist together', () => {
    expect(whitelistSelection(false, profiles)).toEqual([]);
  });

  it('keeps an existing selection when the catalog is temporarily empty', () => {
    expect(whitelistSelection(true, [], [2, 3])).toEqual([2, 3]);
  });
});
