import assert from 'node:assert/strict';
import { test } from 'node:test';

import { formatPrice } from './price.js';

test('formata em reais', () => {
  assert.equal(formatPrice(1234.5), 'R$ 1.234,50');
});
