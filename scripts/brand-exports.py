#!/usr/bin/env python3
"""Export self-contained SVGs from the master drawing. No fonts or pip installs."""
import argparse
from copy import deepcopy
from pathlib import Path
import re
import xml.etree.ElementTree as ET

brand = Path(__file__).resolve().parents[1] / 'web/public/brand'
ns = 'http://www.w3.org/2000/svg'
ET.register_namespace('', ns)
svg = lambda name: f'{{{ns}}}{name}'
source = ET.parse(brand.parents[2] / 'docs/brand/master.svg').getroot()
shapes = {e.get('id'): e for e in source.iter() if e.get('id')}
colors = dict(re.findall(r'--yaji-(\w+):\s*(#[0-9a-fA-F]{6});', (brand / 'tokens.css').read_text()))


def artwork(node, fills=None):
    """Flatten local <use> references for editors and image pipelines."""
    if node.tag == svg('use'):
        child = artwork(shapes[node.attrib['href'][1:]], fills)
        if 'transform' in node.attrib:
            group = ET.Element(svg('g'), {'transform': node.attrib['transform']})
            group.append(child)
            child = group
        if 'data-export-id' in node.attrib:
            child.set('id', node.attrib['data-export-id'])
        return child
    result = deepcopy(node)
    key = result.attrib.pop('id', None)
    if fills and key in fills:
        result.set('fill', fills[key])
    result[:] = [artwork(child, fills) for child in node]
    return result


def render(key, width, fill, title, tile=False, pollen=False):
    root = ET.Element(svg('svg'), {'width': str(width), 'height': '120', 'viewBox': f'0 0 {width} 120', 'fill': fill, 'role': 'img', 'aria-labelledby': 'title'})
    ET.SubElement(root, svg('title'), {'id': 'title'}).text = title
    parent = root
    if tile:
        ET.SubElement(root, svg('rect'), {'width': '120', 'height': '120', 'rx': '24', 'fill': colors['jade']})
        parent = ET.SubElement(root, svg('g'), {'transform': 'translate(6 6) scale(.9)'})
    drawing = artwork(shapes[key], {'florets': colors['gold']} if pollen else None)
    drawing.set('id', 'artwork')
    parent.append(drawing)
    ET.indent(root, '  ')
    return ET.tostring(root, encoding='utf-8') + b'\n'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--check', action='store_true', help='compare the on-disk exports without writing them')
    args = parser.parse_args()
    jade, paper = colors['jade'], colors['paper']
    exports = {
        'yaji.svg': render('signature', 310, jade, '雅集 YAJI · 聚八仙标准组合'),
        'yaji-zh.svg': render('nav-zh', 322, jade, '雅集 · 中文横式'),
        'yaji-en.svg': render('nav-en', 348, jade, 'YAJI · English signature'),
        'mark.svg': render('bloom', 120, jade, '雅集 · 聚八仙花标'),
        'mark-on-jade.svg': render('bloom', 120, paper, '雅集 · 琼白花冠、粟金花心，供深底使用', pollen=True),
        'mark-compact.svg': render('bloom-compact', 120, jade, '雅集 · 32–47 px 花标'),
        'mark-small.svg': render('bloom-small', 120, jade, '雅集 · 小尺寸花标'),
        'yaji-mono.svg': render('signature', 310, '#000000', '雅集 YAJI · 单色组合'),
        'yaji-reverse.svg': render('signature', 310, paper, '雅集 YAJI · 反白组合'),
        'favicon-compact.svg': render('bloom-compact', 120, paper, '雅集', tile=True),
        'favicon.svg': render('bloom-small', 120, paper, '雅集', tile=True),
    }
    outdated = []
    for name, data in exports.items():
        path = brand / name
        if path.is_file() and path.read_bytes() == data:
            continue
        if args.check:
            outdated.append(name)
        else:
            path.write_bytes(data)
    if outdated:
        parser.exit(1, 'Logo exports do not match the master: ' + ', '.join(outdated) + '\n')
    print(f'{len(exports)} brand SVGs match the master.')


if __name__ == '__main__':
    main()
