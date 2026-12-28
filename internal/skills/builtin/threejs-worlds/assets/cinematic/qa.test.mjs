import test from 'node:test';
import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
const threeURL = new URL('./third_party/three/build/three.module.js', import.meta.url).href;
registerHooks({resolve(specifier, context, next){return specifier === 'three' ? {url:threeURL,shortCircuit:true} : next(specifier,context);}});
const {withinRenderBudget} = await import('./qa.mjs');
test('triangle counts over 600k pass unless the caller sets a limit',()=>{
  assert.equal(withinRenderBudget(100, 900000),true);
  assert.equal(withinRenderBudget(100, 900000,{maxTriangles:800000}),false);
  assert.equal(withinRenderBudget(321, 900000),false);
});
