'use strict';
// The mixed-kind detector (#594, mixed-kinds.js) on invented outputs.
const test = require('node:test');
const assert = require('node:assert/strict');
const mk = require('./mixed-kinds.js');

test('mixed-kinds: each value has a kind', () => {
    assert.equal(mk.kind('192.0.2.1'), 'ip');
    assert.equal(mk.kind('2001:db8::1'), 'ip');
    assert.equal(mk.kind('198.51.100.0/24'), 'prefix');
    assert.equal(mk.kind('00:1b:21:3a:4f:01'), 'mac');
    assert.equal(mk.kind('0050.56a1.0001'), 'mac');
    assert.equal(mk.kind('Gi0/1'), 'iface');
    assert.equal(mk.kind('42'), 'num');
    assert.equal(mk.kind('6.2%'), 'num');
    assert.equal(mk.kind('notconnect'), 'word');
    assert.equal(mk.kind('10/100/1000BaseTX'), 'other');
    assert.equal(mk.kind(''), null);
});

test('mixed-kinds: a column read one off gives a mixed field the expected field never holds', () => {
    const expected = [
        { PORT: 'Gi1/0/1', STATUS: 'connected', VLAN: '10' },
        { PORT: 'Gi1/0/2', STATUS: 'notconnect', VLAN: '20' },
    ];
    const good = [{ id: 's', expected, output: [{ rows: [{ port: 'Gi1/0/1', status: 'connected', vlan: '10' }, { port: 'Gi1/0/2', status: 'notconnect', vlan: '20' }] }] }];
    // The second row's vlan read as its status.
    const bad = [{ id: 's', expected, output: [{ rows: [{ port: 'Gi1/0/1', status: 'connected', vlan: '10' }, { port: 'Gi1/0/2', status: '20' }] }] }];
    assert.deepEqual(mk.analyse(good), {});
    const r = mk.analyse(bad)['/rows/status'];
    assert.equal(r.map, 'STATUS');
    assert.deepEqual(r.kinds, { word: 1, num: 1 });
    assert.deepEqual(r.foreign, { num: ['20'] });
    const c = mk.compare(good, bad);
    assert.deepEqual(c.mixed, [0, 1]);
    assert.deepEqual(c.foreign, [0, 1]);
    assert.deepEqual(c.newValues, [{ field: 'status', major: 'word', kind: 'num', values: ['20'], n: 1 }]);
});
