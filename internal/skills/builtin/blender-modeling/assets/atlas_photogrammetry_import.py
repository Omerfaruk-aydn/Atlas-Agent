"""Import a reconstructed PLY and save Blender and GLB outputs."""
import sys
from pathlib import Path
import bpy
out=Path(sys.argv[sys.argv.index('--')+1]).resolve()
bpy.ops.object.select_all(action='SELECT')
bpy.ops.object.delete(use_global=False)
bpy.ops.wm.ply_import(filepath=str(out/'reconstruction.ply'))
obj=bpy.context.selected_objects[0]
obj.name='Calibrated stereo reconstruction'
material=bpy.data.materials.new('Reconstructed vertex color');material.use_nodes=True
nodes=material.node_tree.nodes; shader=nodes.get('Principled BSDF'); color=nodes.new('ShaderNodeVertexColor');color.layer_name='Col';material.node_tree.links.new(color.outputs['Color'],shader.inputs['Base Color']);obj.data.materials.append(material)
bpy.ops.wm.save_as_mainfile(filepath=str(out/'reconstruction.blend'))
bpy.ops.export_scene.gltf(filepath=str(out/'reconstruction.glb'),export_format='GLB')
