//! The `wasi` interfaces a pack imports and this host gives none: a language's
//! runtime asks for all it could ever use, sockets for one, and most packs
//! never call them. The pack loads with nothing behind them. No code of the
//! host's stands there, so there is nothing to grant.

use wasmtime::component::types::{Component, ComponentItem};
use wasmtime::component::{Linker, ResourceType};
use wasmtime::{Engine, Result, bail};

use super::PackState;

/// The host's type of a resource nobody can make.
struct Nothing;

/// Links each interface in `absent`, imports of a component of type `ty`, to
/// functions that end the call.
pub(super) fn link(
    engine: &Engine,
    ty: &Component,
    absent: &[&str],
    linker: &mut Linker<PackState>,
) -> Result<()> {
    // An interface lists a resource it takes from another one as its own. Only
    // the first of them, which is where it comes from, is there to be linked.
    let mut seen: Vec<ResourceType> = Vec::new();
    for (name, item) in ty.imports(engine) {
        let ComponentItem::ComponentInstance(interface) = item.ty else {
            continue;
        };
        let absent = absent.contains(&name);
        for (export, item) in interface.exports(engine) {
            match item.ty {
                ComponentItem::Resource(r) if !seen.contains(&r) => {
                    seen.push(r);
                    if absent {
                        let nothing = ResourceType::host::<Nothing>();
                        linker
                            .instance(name)?
                            .resource(export, nothing, |_, _| Ok(()))?;
                    }
                }
                ComponentItem::ComponentFunc(_) if absent => {
                    let what = format!("{name}#{export}");
                    linker.instance(name)?.func_new(export, move |_, _, _, _| {
                        bail!("it called {what}, which this host gives no pack")
                    })?;
                }
                _ => {}
            }
        }
    }
    Ok(())
}
