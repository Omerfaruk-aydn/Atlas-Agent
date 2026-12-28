"""Generate an original high/low bake fixture with an occluding raised rib."""
import sys
import bpy

bpy.ops.wm.read_factory_settings(use_empty=True)
bpy.ops.mesh.primitive_cube_add(size=2)
low = bpy.context.object
low.name = 'Low'
mat = bpy.data.materials.new('Copper colored fixture')
mat.use_nodes = True
mat.node_tree.nodes['Principled BSDF'].inputs['Base Color'].default_value = (0.55, 0.12, 0.04, 1)
low.data.materials.append(mat)
bpy.ops.object.mode_set(mode='EDIT')
bpy.ops.mesh.select_all(action='SELECT')
bpy.ops.uv.smart_project(island_margin=0.04)
bpy.ops.object.mode_set(mode='OBJECT')
high = low.copy()
high.data = low.data.copy()
high.name = 'High'
bpy.context.scene.collection.objects.link(high)
bpy.ops.object.select_all(action='DESELECT')
high.select_set(True)
bpy.context.view_layer.objects.active = high
bevel = high.modifiers.new('Rounded high detail', 'BEVEL')
bevel.width = 0.1
bevel.segments = 4
bpy.ops.object.modifier_apply(modifier=bevel.name)
bpy.ops.mesh.primitive_cube_add(size=1, location=(0,0,1.06))
rib = bpy.context.object
rib.dimensions = (0.22,1.6,0.2)
bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
rib.data.materials.append(mat)
bpy.ops.object.select_all(action='DESELECT')
rib.select_set(True)
high.select_set(True)
bpy.context.view_layer.objects.active = high
bpy.ops.object.join()
bpy.ops.wm.save_as_mainfile(filepath=sys.argv[sys.argv.index('--') + 1])
