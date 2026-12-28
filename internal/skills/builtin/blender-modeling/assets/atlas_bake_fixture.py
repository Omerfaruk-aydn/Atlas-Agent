"""Create a reproducible original high/low fixture for normal baking."""
import sys
import bpy

bpy.ops.wm.read_factory_settings(use_empty=True)
bpy.ops.mesh.primitive_cube_add(size=2)
low = bpy.context.object
low.name = 'Low'
material = bpy.data.materials.new('Fixture steel')
material.use_nodes = True
low.data.materials.append(material)
bpy.ops.object.mode_set(mode='EDIT')
bpy.ops.mesh.select_all(action='SELECT')
bpy.ops.uv.smart_project(island_margin=0.04)
bpy.ops.object.mode_set(mode='OBJECT')
high = low.copy()
high.data = low.data.copy()
high.name = 'High'
bpy.context.scene.collection.objects.link(high)
bevel = high.modifiers.new('Machined edges', 'BEVEL')
bevel.width = 0.15
bevel.segments = 6
high.modifiers.new('Weighted normals', 'WEIGHTED_NORMAL')
bpy.ops.wm.save_as_mainfile(filepath=sys.argv[sys.argv.index('--') + 1])
