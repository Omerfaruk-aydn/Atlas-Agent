"""Generate calibrated textured stereo images for a real CPU reconstruction test."""
import json
import sys
from pathlib import Path
import bpy
from mathutils import Matrix
out=Path(sys.argv[sys.argv.index('--')+1]).resolve();out.mkdir(parents=True,exist_ok=True)
bpy.ops.object.select_all(action='SELECT');bpy.ops.object.delete(use_global=False)
scene=bpy.context.scene;scene.render.engine='CYCLES';scene.cycles.samples=8
scene.render.resolution_x=640;scene.render.resolution_y=480;scene.render.resolution_percentage=100
scene.world.color=(.8,.8,.8)
mat=bpy.data.materials.new('Stereo test texture');mat.use_nodes=True
nodes=mat.node_tree.nodes;links=mat.node_tree.links
noise=nodes.new('ShaderNodeTexNoise');noise.inputs['Scale'].default_value=12;noise.inputs['Detail'].default_value=2
ramp=nodes.new('ShaderNodeValToRGB');ramp.color_ramp.elements[0].color=(.07,.08,.05,1);ramp.color_ramp.elements[1].color=(.8,.62,.32,1)
links.new(noise.outputs['Fac'],ramp.inputs['Fac'])
import random
rng=random.Random(81); palette=[(rng.random(),rng.random(),rng.random(),1) for _ in range(64*64)]
image=bpy.data.images.new('Feature texture',width=512,height=512)
pixels=[]
for y in range(512):
    for x in range(512): pixels.extend(palette[(y//8)*64+x//8])
image.pixels.foreach_set(pixels);image.pack()
tex=nodes.new('ShaderNodeTexImage');tex.image=image;tex.interpolation='Linear'
links.new(tex.outputs['Color'],nodes.get('Principled BSDF').inputs['Base Color'])
bpy.ops.mesh.primitive_plane_add(size=5,location=(0,0,0));bpy.context.object.data.materials.append(mat)
for x,y,z in [(-.65,.1,.18),(.55,-.35,.28),(.1,.55,.38)]:
    bpy.ops.mesh.primitive_cube_add(size=1,location=(x,y,z));obj=bpy.context.object;obj.scale=(.32,.28,z);bpy.ops.object.transform_apply(location=False,rotation=False,scale=True);obj.data.materials.append(mat)
bpy.ops.object.light_add(type='AREA',location=(0,0,3));bpy.context.object.data.energy=900;bpy.context.object.data.size=4
bpy.ops.object.camera_add(location=(0,0,4));camera=bpy.context.object;camera.data.lens=35;camera.data.sensor_width=36;scene.camera=camera
f=35*640/36;views=[]
for i,x in enumerate([-.36,0,.36]):
    camera.location=(x,0,4);bpy.context.view_layer.update();scene.render.filepath=str(out/f'view{i}.png');bpy.ops.render.render(write_still=True)
    matrix=Matrix.Diagonal((1,-1,-1,1)) @ camera.matrix_world.inverted()
    views.append({'file':f'view{i}.png','rotation':[[matrix[r][c] for c in range(3)] for r in range(3)],'translation':[matrix[r][3] for r in range(3)]})
(out/'cameras.json').write_text(json.dumps({'intrinsics':[[f,0,320],[0,f,240],[0,0,1]],'views':views},indent=2))
