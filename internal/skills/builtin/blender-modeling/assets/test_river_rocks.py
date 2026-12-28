import json, pathlib, struct, unittest
class RocksTest(unittest.TestCase):
 def test_assets(self):
  root=pathlib.Path(__file__).resolve().parents[5]/'dist/river-rocks'
  if not root.exists(): self.skipTest('generated output unavailable')
  manifest=json.loads((root/'manifest.json').read_text())
  self.assertGreaterEqual(len(manifest['variants']),3)
  for item in manifest['variants']:
   data=(root/item['file']).read_bytes(); self.assertEqual(len(data),item['bytes'])
   self.assertEqual(data[:4],b'glTF'); size=struct.unpack_from('<I',data,12)[0]; gltf=json.loads(data[20:20+size])
   tris=sum(gltf['accessors'][p['indices']]['count']//3 for m in gltf['meshes'] for p in m['primitives'])
   self.assertEqual(tris,item['triangles']); self.assertTrue(manifest['max_triangles'] is None or tris<=manifest['max_triangles'])
   self.assertTrue(gltf.get('images')); self.assertTrue(all('bufferView' in i for i in gltf['images']))
if __name__=='__main__': unittest.main()

