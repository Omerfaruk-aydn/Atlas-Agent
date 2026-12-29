"""Procedural vehicle assembly helpers for Blender.

Blender coordinates are X right, Y rear, Z up.  glTF Y-up export maps
(x, y, z) to (x, z, -y), so the vehicle's forward direction is +Z in glTF.
"""

import json
import math
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import atlas_bpy_kit as kit

import bpy
from mathutils import Vector


DEFAULT_DIMS = dict(length=4.92, width=2.0, height=1.82, wheelbase=2.95,
                    track=1.66, wheel_radius=0.40, rim_radius=0.275,
                    tire_width=0.275, ground_clearance=0.22)


def _mesh(name, vertices, faces, collection, material=None):
    mesh = bpy.data.meshes.new(name)
    mesh.from_pydata(vertices, [], faces)
    mesh.update()
    obj = bpy.data.objects.new(name, mesh)
    collection.objects.link(obj)
    if material:
        mesh.materials.append(material)
    return obj


def _material(name, color, metallic=0.0, roughness=0.5, transmission=0.0):
    mat = bpy.data.materials.get(name) or bpy.data.materials.new(name)
    mat.diffuse_color = color
    mat.use_nodes = True
    node = mat.node_tree.nodes.get("Principled BSDF")
    for names, value in ((('Base Color',), color), (('Metallic',), metallic),
                         (('Roughness',), roughness), (('IOR',), 1.5),
                         (('Transmission Weight', 'Transmission'), transmission)):
        for name in names:
            socket = node.inputs.get(name)
            if socket is not None:
                socket.default_value = value
                break
    return mat


def _ring(name, profile, collection, material, segments=64):
    """Make a closed surface of revolution around local X."""
    verts = []
    for x, radius in profile:
        for i in range(segments):
            angle = 2 * math.pi * i / segments
            verts.append((x, radius * math.cos(angle), radius * math.sin(angle)))
    faces = []
    for j in range(len(profile)):
        k = (j + 1) % len(profile)
        for i in range(segments):
            n = (i + 1) % segments
            faces.append((j * segments + i, j * segments + n,
                          k * segments + n, k * segments + i))
    obj = _mesh(name, verts, faces, collection, material)
    for poly in obj.data.polygons:
        poly.use_smooth = True
    return obj


def _arch_cutter(name, hub, radius, half_width, collection):
    segments = 64
    vertices = []
    for x in (-half_width, half_width):
        for i in range(segments):
            angle = 2 * math.pi * i / segments
            vertices.append((x, radius * math.cos(angle), radius * math.sin(angle)))
    faces = [tuple(reversed(range(segments))),
             tuple(segments + i for i in range(segments))]
    for i in range(segments):
        n = (i + 1) % segments
        faces.append((i, n, segments + n, segments + i))
    cutter = _mesh(name, vertices, faces, collection)
    cutter.location = hub
    cutter.hide_render = True
    cutter.hide_set(True)
    return cutter


# Detailed vehicle construction. All dimensions are expressed in metres.
def _cube(name, location, scale, collection, material, bevel=0.02):
    bpy.ops.mesh.primitive_cube_add(size=1, location=location)
    obj = bpy.context.object
    obj.name = name
    for col in list(obj.users_collection):
        col.objects.unlink(obj)
    collection.objects.link(obj)
    obj.dimensions = scale
    bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
    if material:
        obj.data.materials.append(material)
    if bevel:
        mod = obj.modifiers.new('Soft tool radii', 'BEVEL')
        mod.width = bevel
        mod.segments = 3
        obj.modifiers.new('Weighted normals', 'WEIGHTED_NORMAL')
    return obj


def _surface(name, vertices, collection, material, thickness=0.0):
    obj = _mesh(name, vertices, [tuple(range(len(vertices)))], collection, material)
    if thickness:
        mod = obj.modifiers.new('Laminated thickness', 'SOLIDIFY')
        mod.thickness = thickness
    return obj


def _bar(name, start, end, radius, collection, material, vertices=12):
    a, b = Vector(start), Vector(end)
    delta = b - a
    bpy.ops.mesh.primitive_cylinder_add(vertices=vertices, radius=radius, depth=delta.length,
                                        location=(a + b) / 2)
    obj = bpy.context.object
    obj.name = name
    for col in list(obj.users_collection):
        col.objects.unlink(obj)
    collection.objects.link(obj)
    obj.rotation_euler = delta.to_track_quat('Z', 'Y').to_euler()
    if material:
        obj.data.materials.append(material)
    for polygon in obj.data.polygons:
        polygon.use_smooth = True
    return obj


def _cylinder(name, loc, radius, depth, collection, material, vertices=64):
    obj = _bar(name, (loc[0] - depth / 2, loc[1], loc[2]),
               (loc[0] + depth / 2, loc[1], loc[2]), radius, collection, material, vertices)
    return obj


def _paint_material(name, color, metallic=0.0, roughness=0.4, transmission=0.0,
                    coat=0.0, emission=None):
    mat = _material(name, color, metallic, roughness, transmission)
    node = mat.node_tree.nodes.get('Principled BSDF')
    for key, value in (('Coat Weight', coat), ('Coat Roughness', 0.03),
                       ('Emission Color', emission or (0, 0, 0, 1)),
                       ('Emission Strength', 3.0 if emission else 0.0)):
        if node.inputs.get(key) is not None:
            node.inputs[key].default_value = value
    return mat


def _lower_body(collection, dims, paint, levels):
    length, width, clearance = dims['length'], dims['width'], dims['ground_clearance']
    verts = []
    # Dense longitudinal sections describe the hood, shoulders and fender blisters.
    count = 29
    for i in range(count):
        t = -1 + 2 * i / (count - 1)
        y = t * length / 2
        end = max(0.0, (abs(t) - .83) / .17)
        flare = sum(math.exp(-((y - axle * dims['wheelbase'] / 2) / .43) ** 2)
                    for axle in (-1, 1))
        half = width * (.485 - .07 * end + .013 * flare)
        top = 1.13 - .12 * max(0, -t - .48) - .07 * max(0, t - .75)
        section = [(-half*.91, clearance), (-half, clearance+.09),
                   (-half, .72), (-half*.98, .99), (-half*.88, top),
                   (-half*.62, top+.045), (0, top+.065),
                   (half*.62, top+.045), (half*.88, top),
                   (half*.98, .99), (half, .72), (half, clearance+.09),
                   (half*.91, clearance)]
        verts.extend((x, y, z) for x, z in section)
    n = 13
    faces = []
    for j in range(count-1):
        for i in range(n):
            k = (i+1) % n
            faces.append((j*n+i, (j+1)*n+i, (j+1)*n+k, j*n+k))
    faces.extend((tuple(reversed(range(n))), tuple((count-1)*n+i for i in range(n))))
    obj = _mesh('Body', verts, faces, collection, paint)
    sub = obj.modifiers.new('Sculpted surface', 'SUBSURF')
    sub.levels = max(0, min(int(levels), 3))
    sub.render_levels = sub.levels
    for poly in obj.data.polygons:
        poly.use_smooth = True
    for key, side, axle in (('FL',-1,-1),('FR',1,-1),('RL',-1,1),('RR',1,1)):
        hub = (side*dims['track']/2, axle*dims['wheelbase']/2, dims['wheel_radius'])
        cutter = _arch_cutter('ArchCutter_'+key, hub, dims['wheel_radius']*1.16,
                              dims['tire_width']*.85, collection)
        boolean = obj.modifiers.new('Cut arch '+key, 'BOOLEAN')
        boolean.operation = 'DIFFERENCE'
        boolean.solver = 'EXACT'
        boolean.object = cutter
    return obj


def _arch(name, hub, radius, x, width, collection, material):
    verts, faces = [], []
    segments = 48
    for i in range(segments+1):
        a = math.pi * i / segments
        for r in (radius, radius+width):
            verts.append((x, hub[1] + r*math.cos(a), hub[2] + r*math.sin(a)))
    for i in range(segments):
        faces.append((2*i,2*i+1,2*i+3,2*i+2))
    obj = _mesh(name, verts, faces, collection, material)
    solid = obj.modifiers.new('Trim thickness', 'SOLIDIFY')
    solid.thickness = .012
    return obj


def _parent_local(obj, parent, hub):
    obj.parent = parent
    obj.location -= Vector(hub)


def _vehicle_wheel(key, side, axle, dims, collection, mats):
    r, rim, w = dims['wheel_radius'], dims['rim_radius'], dims['tire_width']
    hub = Vector((side*dims['track']/2, axle*dims['wheelbase']/2, r))
    profile = [(-w/2,rim),(-w/2,r*.86),(-w*.46,r*.95),(-w*.36,r*.99),
               (-w*.27,r),(w*.27,r),(w*.36,r*.99),(w*.46,r*.95),
               (w/2,r*.86),(w/2,rim)]
    wheel = _ring('Wheel_'+key, profile, collection, mats['rubber'], 96)
    wheel.location = hub
    outer = side*w*.505
    barrel = _ring('Rim_'+key, [(-w*.48,rim*.82),(-w*.48,rim*.98),
                   (w*.48,rim*.98),(w*.48,rim*.82)], collection, mats['alloy'], 80)
    barrel.parent = wheel
    rotor = _cylinder('Rotor_'+key, (hub.x+side*w*.29,hub.y,hub.z), rim*.78,
                      .018, collection, mats['rotor'])
    _parent_local(rotor, wheel, hub)
    center = _cylinder('Hub_'+key, (hub.x+outer,hub.y,hub.z), rim*.20, .035,
                       collection, mats['alloy'])
    _parent_local(center, wheel, hub)
    for i in range(10):
        a = 2*math.pi*i/10
        start = (hub.x+outer, hub.y+rim*.18*math.cos(a), hub.z+rim*.18*math.sin(a))
        end = (hub.x+outer-side*.018, hub.y+rim*.91*math.cos(a+.10),
               hub.z+rim*.91*math.sin(a+.10))
        spoke = _bar('Spoke_%s_%02d' % (key,i), start, end, rim*.055,
                     collection, mats['alloy'], 12)
        _parent_local(spoke, wheel, hub)
    for i in range(5):
        a = 2*math.pi*i/5
        lug = _cylinder('Lug_%s_%d' % (key,i),
              (hub.x+outer+side*.02,hub.y+rim*.12*math.cos(a),hub.z+rim*.12*math.sin(a)),
              .013,.012,collection,mats['rotor'],12)
        _parent_local(lug, wheel, hub)
    caliper = _cube('Caliper_'+key, (hub.x+side*w*.32, hub.y-rim*.57,hub.z+rim*.30),
                    (.08,.12,.25), collection, mats['caliper'], .035)
    _arch('ArchFlare_'+key, hub, r*1.17, side*(dims['width']*.49+.008), .052,
          collection, mats['trim'])
    _arch('WheelWell_'+key, hub, r*1.13, side*(dims['track']/2-w*.45), .09,
          collection, mats['rubber'])
    return wheel, caliper


def _wheel_well(name, side, axle, dims, collection, material):
    """Cover the arch with a drum and backing inboard of the tyre."""
    radius = dims['wheel_radius'] * 1.145
    hub_y, hub_z = axle*dims['wheelbase']/2, dims['wheel_radius']
    inner = side*(dims['track']/2-dims['tire_width']*.60)
    outer = side*(dims['track']/2+dims['tire_width']*.44)
    a0 = math.asin(max(-1.0, min(0.0, (dims['ground_clearance']-hub_z)/radius)))
    angles = [a0+(math.pi-2*a0)*i/48 for i in range(49)]
    verts = [(x, hub_y+radius*math.cos(a), hub_z+radius*math.sin(a))
             for x in (inner, outer) for a in angles]
    faces = [(i,i+1,49+i+1,49+i) for i in range(48)]
    center = len(verts)
    verts.append((inner, hub_y, hub_z))
    faces.extend((center,i+1,i) for i in range(48))
    obj = _mesh(name, verts, faces, collection, material)
    for poly in obj.data.polygons:
        poly.use_smooth = True
    return obj


def build_luxury_suv(name='Aurum_GLX', dims=None, palette=None, subdiv_levels=1,
                     interior=True, collection_name='HeroVehicle'):
    dims = {**DEFAULT_DIMS, **(dims or {})}
    if any(not isinstance(v, (int, float)) or not math.isfinite(v) or v <= 0 for v in dims.values()):
        raise ValueError('Vehicle dimensions must be positive finite numbers')
    if dims['rim_radius'] >= dims['wheel_radius'] or dims['track'] >= dims['width']:
        raise ValueError('Invalid wheel or track dimensions')
    collection = bpy.data.collections.new(collection_name)
    bpy.context.scene.collection.children.link(collection)
    before = set(bpy.data.objects)
    L, W, H = dims['length'], dims['width'], dims['height']
    sy, sx, sz = L/4.92, W/2, H/1.82
    rows = [(0,.98,.30,.76),(.08,1.04,.29,.88),(.24,1.07,.27,.96),
            (.65,1.10,.24,.99),(.985,1.12,.22,1.0),
            (1.35,1.17,.22,.985),(1.5,1.30,.22,.975),(1.75,1.55,.22,.97),
            (2.05,1.80,.22,.965),(2.25,1.82,.22,.965),(2.7,1.81,.22,.965),
            (3.1,1.80,.22,.97),(3.5,1.79,.22,.985),(3.935,1.77,.22,1),
            (4.05,1.76,.22,.99),(4.10,1.75,.22,.985),(4.25,1.62,.23,.97),
            (4.45,1.42,.25,.95),(4.70,1.18,.28,.91),(4.85,1.12,.31,.85),
            (4.92,1.05,.34,.74)]
    profiles = {'dims': (L,W,H), 'side_profile': [
        {'x':x*sy,'top':t*sz,'bottom':max(dims['ground_clearance'],b*sz)} for x,t,b,w in rows],
        'plan':[{'x':x*sy,'half_width':w*sx} for x,t,b,w in rows]}
    def suv_section(hw, zb, zt, t):
        belt = min(.90, max(.48, (1.13*sz-zb)/(zt-zb)))
        tumble = min(.18, max(0, (zt/sz-1.15)*.28))
        return kit.superellipse_section(hw,zb,zt,n=32,exponent=3.4,
                                        tumblehome=tumble,belt=belt,flat_bottom=.7)
    body = kit.body_from_profiles('Body',profiles,stations=64,section=suv_section,
                                  smooth=0,clearance=dims['ground_clearance'],end_round=.004)
    kit.assign(body,kit.car_paint(name+'_Paint',color=tuple((palette or {}).get('paint',(.035,.075,.14))[:3]),
                                  metallic=.65,roughness=.22))
    for region, move in (('front_fender_peak',(.012,0,.008)),('rear_haunch',(.012,0,.006)),
                         ('hood',(0,0,.004)),('shoulder',(.006,0,0))):
        kit.shape(body,region,move=move)
    kit.subsurf(body,max(0,min(int(subdiv_levels),3)))
    cutters = kit.collection('Cutters')
    for key,side,axle in (('FL',-1,-1),('FR',1,-1),('RL',-1,1),('RR',1,1)):
        hub = (side*dims['track']/2,axle*dims['wheelbase']/2,dims['wheel_radius'])
        cutter = _arch_cutter('ArchCutter_'+key,hub,dims['wheel_radius']*1.17,W*.32,cutters)
        mod = body.modifiers.new('Arch_'+key,'BOOLEAN')
        mod.operation, mod.solver, mod.object = 'DIFFERENCE','EXACT',cutter
    glassmat = kit.material_preset('glass',name=name+'_Glass',color=(.025,.045,.065),
                                   Transmission_Weight=.72,Roughness=.02)
    black = kit.material_preset('plastic_gloss_black')
    trim = kit.material_preset('plastic_black')
    alloy = kit.material_preset('wheel_alloy')
    glass = []
    def add_window(n, outline, view, mirror=False):
        result = kit.window(body,n,outline,view=view,mirror=mirror,material=glassmat)
        value = result['glass']
        glass.extend(value if isinstance(value,list) else [value])
    add_window('Glass_Windshield',[(-.57*sx,1.25*sz),(.57*sx,1.25*sz),
               (.55*sx,1.68*sz),(-.55*sx,1.68*sz)],'front')
    add_window('Glass_Rear',[(-.54*sx,1.24*sz),(.54*sx,1.24*sz),
               (.50*sx,1.63*sz),(-.50*sx,1.63*sz)],'rear')
    add_window('Glass_Side_R',[(-.60*sy,1.19*sz),(1.65*sy,1.19*sz),
               (1.48*sy,1.62*sz),(-.18*sy,1.62*sz)],'right',True)
    glass.append(kit.surface_patch(body,[(-.48*sx,-.25*sy),(.48*sx,-.25*sy),
                 (.48*sx,1.2*sy),(-.48*sx,1.2*sy)],view='top',
                 name='Glass_Sunroof',offset=.002,material=glassmat))
    for side,view in (('R','right'),('L','left')):
        for n,y in (('B',.05),('C',.95)):
            kit.surface_patch(body,[(y*sy-.025,1.20*sz),(y*sy+.025,1.20*sz),
                (y*sy+.025,1.62*sz),(y*sy-.025,1.62*sz)],view=view,
                name='Pillar_'+n+'_'+side,offset=.003,material=black)
    def projected_tube(n, points, view, material, radius, offset=.004, closed=False):
        hits = kit.project(body, points, view=view)
        if any(hit is None for hit in hits):
            raise ValueError(n + ': projection misses body')
        return kit.tube(n, [loc + normal*offset for loc, normal in hits],
                        radius=radius, closed=closed, material=material)

    outline = kit.rounded_rect(0,.72*sz,.95*sx,.34*sz,.06*sz)
    kit.recess(body,outline,depth=.025,name='Grille')
    grille = kit.housing(body,outline,depth=.025,name='Grille',material=black)
    projected_tube('Grille_Frame', outline, 'front', alloy, .014, closed=True)
    for k in range(-6, 7):
        projected_tube('Grille_Bar_%02d' % (k+6),
                       [(k*.068*sx,z*sz) for z in (.565,.64,.72,.80,.875)],
                       'front', alloy, .006, offset=-.012)
    lower = kit.rounded_rect(0,.43*sz,1.05*sx,.11*sz,.035*sz)
    kit.recess(body,lower,depth=.018,name='LowerIntake')
    kit.housing(body,lower,depth=.018,name='LowerIntake',material=trim)
    kit.surface_patch(body,kit.rounded_rect(0,.33*sz,1.0*sx,.055*sz,.02*sz),
                      name='FrontSkidPlate',offset=.004,material=alloy)
    outline = kit.rounded_rect(.62*sx,.88*sz,.32*sx,.085*sz,.025*sz)
    lights = kit.light_unit(body,'Headlight_R',outline,mirror=True,depth=.015,strength=18.0,
        elements=[{'kind':'projector','center':(.56*sx,.88*sz),'radius':.020,'inset':-.004},
                  {'kind':'projector','center':(.65*sx,.88*sz),'radius':.020,'inset':-.004},
                  {'kind':'strip','points':[(.49*sx,.906*sz),(.74*sx,.906*sz),
                                            (.75*sx,.86*sz)],'width':.008,'inset':-.004}])
    red = kit.material_preset('lens_red')
    outline = kit.rounded_rect(.52*sx,1.04*sz,.38*sx,.065*sz,.02*sz)
    tail = kit.light_unit(body,'Taillight_R',outline,view='rear',mirror=True,depth=.01,
        lens_material=red,light_color=(1,.03,.02),strength=20.0,elements=[{'kind':'strip',
        'points':[(.35*sx,1.04*sz),(.69*sx,1.04*sz)],'width':.012}])
    kit.surface_patch(body,kit.rounded_rect(0,1.055*sz,.69*sx,.035*sz,.012*sz),
                      view='rear',name='CenterTaillight',offset=.003,material=red)
    projected_tube('CenterTaillight_LED',[(x*sx,1.055*sz) for x in (-.34,-.17,0,.17,.34)],
                   'rear',kit.emissive('CenterTaillight_Emission',(1,.03,.02),20),.006,offset=.007)
    pocket = kit.rounded_rect(0,.84*sz,.54*sx,.14*sz,.025*sz)
    kit.recess(body,pocket,view='rear',depth=.02,name='RearPlatePocket')
    kit.housing(body,pocket,view='rear',depth=.02,name='RearPlatePocket',material=trim)
    kit.surface_patch(body,kit.rounded_rect(0,.38*sz,1.18*sx,.13*sz,.035*sz),
                      view='rear',name='RearDiffuser',offset=.003,material=trim)
    for side, label in ((-1,'L'),(1,'R')):
        for index, x in enumerate((.51,.61)):
            hit = kit.project(body,[(side*x*sx,.37*sz)],view='rear')[0]
            if hit is None:
                raise ValueError('Exhaust projection misses body')
            loc, normal = hit
            center = loc + normal*.015
            points = [center + Vector((.039*math.cos(a),0,.026*math.sin(a)))
                      for a in (2*math.pi*i/32 for i in range(32))]
            kit.tube('Exhaust_'+label+'_'+str(index+1),points,radius=.007,closed=True,material=alloy)
    kit.surface_patch(body,[(-.56*sx,1.38*sy),(.56*sx,1.38*sy),
                            (.56*sx,1.62*sy),(-.56*sx,1.62*sy)],
                      view='top',name='RoofSpoiler',offset=.035,thickness=.035,
                      material=body.data.materials[0])
    kit.door_handle(body,(-.25*sy,.96*sz),name='Handle_F_R',mirror=True)
    kit.door_handle(body,(.72*sy,.96*sz),name='Handle_R_R',mirror=True)
    kit.mirror_unit(body,(-.83*sy,1.08*sz),size=(.11,.14,.11),name='Mirror_R',material=body.data.materials[0])
    for side in (-1,1):
        rail_pts = []
        for y in (-.22*sy,.35*sy,.95*sy,1.35*sy):
            hit = kit.project(body,[(side*.62*sx,y)],view='top')[0]
            if hit:
                rail_pts.append(hit[0]+hit[1]*.015)
        if len(rail_pts)>1:
            kit.tube('RoofRail_'+('R' if side>0 else 'L'),rail_pts,radius=.014,material=alloy)
        limit = dims['wheelbase']/2-dims['wheel_radius']*1.28
        if limit <= 0:
            raise ValueError('Wheelbase too short for rocker trim')
        _cube('Rocker_'+('R' if side>0 else 'L'),(side*W*.48,0,.32*sz),
              (.025,limit*2,.08*sz),collection,trim,.01)
    wheels, calipers = {}, {}
    for key,side,axle in (('fl',-1,-1),('fr',1,-1),('rl',-1,1),('rr',1,1)):
        root = kit.wheel('Wheel_'+key.upper(),radius=dims['wheel_radius'],width=dims['tire_width'],
                         rim_radius=dims['rim_radius'],spokes=5,style='twin',tread_blocks=36,
                         side='right' if side>0 else 'left',brake=True,caliper_color=(.7,.32,.06))
        kit.place_wheel(root,side*dims['track']/2,axle*dims['wheelbase']/2)
        bpy.context.view_layer.update()
        cal = bpy.data.objects['Wheel_'+key.upper()+'_Caliper']
        world = cal.matrix_world.copy()
        cal.parent = None
        cal.matrix_world = world
        cal.name = 'Caliper_'+key.upper()
        wheels[key], calipers[key] = root, cal
        _wheel_well('WheelWell_'+key.upper(),side,axle,dims,collection,trim)
        _arch('ArchFlare_'+key.upper(),root.location,dims['wheel_radius']*1.19,
              side*(W*.49+.008),.025,collection,trim)
    interior_objects, steering = [], None
    if interior:
        leather = kit.material_preset('leather')
        def cabin(n,loc,size,mat=leather):
            obj = _cube(n,loc,size,collection,mat,.035)
            interior_objects.append(obj)
            return obj
        cabin('Interior_Floor',(0,0,.72*sz),(W*.65,2.5*sy,.08))
        cabin('Dashboard',(0,-.65*sy,1.04*sz),(W*.68,.28*sy,.15*sz),trim)
        cabin('Screen',(0,-.55*sy,1.14*sz),(.65,.035,.12),black)
        cabin('CenterConsole',(0,.1*sy,.90*sz),(.24,.7*sy,.16),trim)
        for side in (-1,1):
            cabin('Seat_'+('L' if side<0 else 'R'),(side*.42*sx,0,.88*sz),(.45,.5,.18))
            cabin('SeatBack_'+('L' if side<0 else 'R'),(side*.42*sx,.24*sy,1.15*sz),(.45,.16,.55))
        cabin('RearBench',(0,1.0*sy,.9*sz),(W*.65,.48,.18))
        steering = _ring('Steering_Wheel',[(-.012,.16),(-.012,.18),(.012,.18),(.012,.16)],collection,trim)
        steering.location=(-.42*sx,-.48*sy,1.20*sz)
        steering.rotation_euler[2]=math.pi/2
    for obj in set(bpy.data.objects)-before:
        if obj.hide_render or obj.name.startswith(('cutter_','ArchCutter_')):
            continue
        for col in list(obj.users_collection):
            col.objects.unlink(obj)
        collection.objects.link(obj)
    return dict(name=name,collection=collection,dims=dims,body=body,wheels=wheels,
                calipers=calipers,glass=glass,headlights=lights['lens'],taillights=tail['lens'][0],
                grille=grille,interior=interior,interior_objects=interior_objects,steering_wheel=steering)


def build_vehicle_assembly(name='Aurum_GLX', style='luxury_suv', **kwargs):
    if style not in ('luxury_suv','sport_suv'):
        raise ValueError('Unsupported vehicle style: '+str(style))
    return build_luxury_suv(name=name, **kwargs)


def audit_vehicle_assembly(info_dict):
    """Measure evaluated meshes, semantic components, and wheel hub positions."""
    bpy.context.view_layer.update()
    graph = bpy.context.evaluated_depsgraph_get()
    failures, bounds, triangles = [], [], 0
    body_min = None
    for obj in info_dict['collection'].objects:
        if obj.type != 'MESH' or obj.hide_render:
            continue
        evaluated = obj.evaluated_get(graph)
        mesh = evaluated.to_mesh()
        try:
            mesh.calc_loop_triangles()
            triangles += len(mesh.loop_triangles)
            points = [evaluated.matrix_world @ v.co for v in mesh.vertices]
            if any(not all(math.isfinite(c) for c in p) for p in points):
                failures.append('Non-finite vertices: '+obj.name)
            bounds.extend(points)
            if obj == info_dict['body'] and points:
                body_min = min(p.z for p in points)
        finally:
            evaluated.to_mesh_clear()
    dims = info_dict['dims']
    if not bounds:
        failures.append('No evaluated geometry')
        minimum = maximum = (0,0,0)
    else:
        minimum = tuple(min(p[i] for p in bounds) for i in range(3))
        maximum = tuple(max(p[i] for p in bounds) for i in range(3))
        if abs(minimum[2]) >= .005:
            failures.append('Ground contact outside tolerance')
        spans = [maximum[i]-minimum[i] for i in range(3)]
        if not dims['length']*.93 <= spans[1] <= dims['length']*1.06:
            failures.append('Length outside tolerance')
        if not dims['width']*.95 <= spans[0] <= dims['width']*1.16:
            failures.append('Width outside tolerance')
        if not dims['height']*.94 <= spans[2] <= dims['height']*1.06:
            failures.append('Height outside tolerance')
    if body_min is None or body_min < dims['ground_clearance']*.70:
        failures.append('Body ground clearance outside tolerance')
    if not 30000 <= triangles <= 180000:
        failures.append('Triangle count outside 30000..180000')
    for key in ('fl','fr','rl','rr'):
        obj = info_dict['wheels'].get(key)
        side, axle = (-1 if key[1]=='l' else 1), (-1 if key[0]=='f' else 1)
        expected = Vector((side*dims['track']/2,axle*dims['wheelbase']/2,dims['wheel_radius']))
        if obj is None:
            failures.append('Missing wheel '+key)
            continue
        if (obj.matrix_world.translation-expected).length >= .0001:
            failures.append('Wheel hub outside tolerance: '+key)
        # The outside tread is a complete regular ring, so its radial extrema
        # must coincide with the specified radius at every angular sample.
        tire = bpy.data.objects.get(obj.name + '_Tire')
        radii = [math.hypot(v.co.y,v.co.z) for v in tire.data.vertices] if tire else []
        outer = [v for v in radii if v > dims['wheel_radius']*.995]
        if not outer or abs(max(outer)-dims['wheel_radius']) > .001:
            failures.append('Wheel tread runout: '+key)
        caliper = info_dict['calipers'].get(key)
        if not caliper or caliper.parent is not None or not len(caliper.data.polygons):
            failures.append('Missing or rotating caliper: '+key)
    # Test the entire swept tyre volume against chassis meshes. Brake calipers
    # are intentionally inside the wheel barrel and are not bodywork.
    from mathutils.bvhtree import BVHTree
    cylinders = {}
    radius, half_width = dims['wheel_radius'] - .001, dims['tire_width']/2 - .001
    for key, root in info_dict['wheels'].items():
        center = root.matrix_world.translation
        vertices = [(center.x+x, center.y+radius*math.cos(a), center.z+radius*math.sin(a))
                    for x in (-half_width, half_width)
                    for a in (2*math.pi*i/64 for i in range(64))]
        faces = [tuple(reversed(range(64))), tuple(range(64,128))]
        faces += [(i,(i+1)%64,64+(i+1)%64,64+i) for i in range(64)]
        cylinders[key] = (center.copy(), BVHTree.FromPolygons(vertices, faces))
    wheel_roots = set(info_dict['wheels'].values())
    fixed_brakes = set(info_dict['calipers'].values())
    for obj in info_dict['collection'].objects:
        if obj.type != 'MESH' or obj.hide_render or obj in fixed_brakes:
            continue
        ancestor = obj.parent
        while ancestor and ancestor not in wheel_roots:
            ancestor = ancestor.parent
        if ancestor in wheel_roots:
            continue
        corners = [obj.matrix_world @ Vector(c) for c in obj.bound_box]
        candidates = [(key, center, tree) for key, (center, tree) in cylinders.items()
            if min(p.x for p in corners) < center.x + half_width
            and max(p.x for p in corners) > center.x - half_width
            and min(p.y for p in corners) < center.y + radius
            and max(p.y for p in corners) > center.y - radius
            and min(p.z for p in corners) < center.z + radius
            and max(p.z for p in corners) > center.z - radius]
        if not candidates:
            continue
        evaluated = obj.evaluated_get(graph)
        mesh = evaluated.to_mesh()
        try:
            vertices = [evaluated.matrix_world @ v.co for v in mesh.vertices]
            faces = [tuple(p.vertices) for p in mesh.polygons]
            if not faces:
                continue
            tree = BVHTree.FromPolygons(vertices, faces)
            for key, center, cylinder in candidates:
                inside = any(abs(p.x-center.x) < half_width and
                             (p.y-center.y)**2 + (p.z-center.z)**2 < radius**2
                             for p in vertices)
                if inside or tree.overlap(cylinder):
                    failures.append('Tyre interference: '+obj.name+' / '+key)
        finally:
            evaluated.to_mesh_clear()
    for key in ('body','glass','headlights','taillights','grille'):
        if not info_dict.get(key):
            failures.append('Missing semantic part: '+key)
    names = [o.name for o in info_dict['collection'].objects if o.type == 'MESH']
    for prefix in ('Mirror_','RoofRail_'):
        if not any(n.startswith(prefix) for n in names):
            failures.append('Missing semantic part: '+prefix)
    if info_dict['interior'] and (not info_dict['interior_objects'] or not info_dict['steering_wheel']):
        failures.append('Missing interior or steering wheel')
    return dict(ok=not failures,failures=failures,triangles=triangles,
                bounds_blender={'min':list(minimum),'max':list(maximum)},
                body_min_z=body_min)


def _glb_document(path):
    import struct
    with open(path,'rb') as stream:
        magic, version, length = struct.unpack('<4sII',stream.read(12))
        size, kind = struct.unpack('<I4s',stream.read(8))
        if magic != b'glTF' or version != 2 or kind != b'JSON':
            raise ValueError('Invalid GLB header')
        return json.loads(stream.read(size).decode('utf-8'))


def _gltf_world_matrices(document):
    from mathutils import Matrix, Quaternion
    nodes = document.get('nodes',[])
    result = {}
    def visit(index, parent):
        node = nodes[index]
        if 'matrix' in node:
            values = node['matrix']
            local = Matrix([[values[c*4+r] for c in range(4)] for r in range(4)])
        else:
            t = Matrix.Translation(node.get('translation',(0,0,0)))
            q = node.get('rotation',(0,0,0,1))
            rot = Quaternion((q[3],q[0],q[1],q[2])).to_matrix().to_4x4()
            s = node.get('scale',(1,1,1))
            local = t @ rot @ Matrix.Diagonal((s[0],s[1],s[2],1))
        world = parent @ local
        result[node.get('name','')] = world
        for child in node.get('children',[]):
            visit(child,world)
    scene = document.get('scene',0)
    for index in document['scenes'][scene].get('nodes',[]):
        visit(index,Matrix.Identity(4))
    return result


def export_vehicle_glb(filepath, info_dict=None, draco=False, apply_modifiers=True):
    """Export selected vehicle, then derive hub coordinates from the actual GLB."""
    if info_dict is None:
        raise ValueError('info_dict is required')
    audit = audit_vehicle_assembly(info_dict)
    if not audit['ok']:
        raise ValueError('Vehicle audit failed: '+', '.join(audit['failures']))
    filepath = os.path.abspath(filepath)
    os.makedirs(os.path.dirname(filepath),exist_ok=True)
    selected, active = list(bpy.context.selected_objects), bpy.context.view_layer.objects.active
    try:
        bpy.ops.object.select_all(action='DESELECT')
        for obj in info_dict['collection'].objects:
            if not obj.hide_render:
                obj.select_set(True)
        kwargs = dict(filepath=filepath, export_format='GLB', use_selection=True,
                      export_yup=True, export_apply=apply_modifiers,
                      export_draco_mesh_compression_enable=draco)
        props = bpy.ops.export_scene.gltf.get_rna_type().properties.keys()
        result = bpy.ops.export_scene.gltf(**{k:v for k,v in kwargs.items() if k in props})
        if 'FINISHED' not in result:
            raise RuntimeError('GLB export failed')
    finally:
        bpy.ops.object.select_all(action='DESELECT')
        for obj in selected:
            obj.select_set(True)
        bpy.context.view_layer.objects.active=active
    matrices = _gltf_world_matrices(_glb_document(filepath))
    hubs = {key:list(matrices[obj.name].translation) for key,obj in info_dict['wheels'].items()}
    front = (hubs['fl'][2]+hubs['fr'][2])/2
    rear = (hubs['rl'][2]+hubs['rr'][2])/2
    if abs(front-rear) < .001:
        raise ValueError('Exported wheel nodes do not establish glTF forward axis')
    bounds = audit['bounds_blender']
    dims = info_dict['dims']
    nodes = dict(body=info_dict['body'].name,glass=[o.name for o in info_dict['glass']],
                 wheels={k:o.name for k,o in info_dict['wheels'].items()},
                 calipers={k:o.name for k,o in info_dict['calipers'].items()},
                 steering_wheel=info_dict['steering_wheel'].name if info_dict['steering_wheel'] else None,
                 headlights_emissive=[o.name for o in info_dict['headlights']],
                 taillights_emissive=info_dict['taillights'].name,
                 interior=[o.name for o in info_dict['interior_objects']])
    manifest = dict(name=info_dict['name'],dimensions=dims,
        evaluated_bounds_gltf={'min':[bounds['min'][0],bounds['min'][2],-bounds['max'][1]],
                               'max':[bounds['max'][0],bounds['max'][2],-bounds['min'][1]]},
        forward_axis_gltf='+Z' if front>rear else '-Z',up_axis_gltf='+Y',
        wheel_hubs_gltf=hubs,nodes=nodes,audit=audit,
        **{k:dims[k] for k in ('wheel_radius','rim_radius','tire_width','wheelbase','track','ground_clearance')})
    manifest_path=os.path.splitext(filepath)[0]+'.manifest.json'
    with open(manifest_path,'w',encoding='utf-8') as stream:
        json.dump(manifest,stream,indent=2)
    return dict(filepath=filepath,manifest_path=manifest_path,manifest=manifest)


