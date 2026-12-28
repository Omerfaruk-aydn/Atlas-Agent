"""Validate the packaged heritage house GLB."""
import json, pathlib, struct, unittest
class HeritageMillTest(unittest.TestCase):
 def test_glb(self):
  root=pathlib.Path(__file__).resolve().parents[5]/'dist/heritage-mill'
  if not root.exists(): self.skipTest('Generated heritage mill absent')
  manifest=json.loads((root/'manifest.json').read_text()); data=(root/manifest['file']).read_bytes()
  self.assertEqual(data[:4],b'glTF'); size=struct.unpack_from('<I',data,12)[0]; doc=json.loads(data[20:20+size]); self.assertGreaterEqual(len(doc['meshes']),8)
  self.assertTrue(all('bufferView' in image for image in doc['images']))
  self.assertTrue(any('normalTexture' in mat and 'baseColorTexture' in mat.get('pbrMetallicRoughness',{}) for mat in doc['materials']))
if __name__=='__main__': unittest.main()
