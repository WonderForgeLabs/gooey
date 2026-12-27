//! One pack calling another (`docs/specs/2026-12-24-gooey-pack-grants.md`
//! §6): a pack's import of an interface that is not the host's is linked to
//! the package above it in the page that exports it.
//!
//! The host reads the interface from the two components and passes the
//! values on, so it needs no bindings for it. The pack that is called runs
//! in a store of its own, which the caller's instance owns: it is started at
//! the first call, and ends with the caller's instance. A caller and what it
//! calls, however deep, use one budget of fuel, time and memory: the
//! caller's.

use std::sync::Arc;
use std::time::Instant;

use opentelemetry::KeyValue;
use wasmtime::component::types::{
    Component as Type, ComponentFunc, ComponentInstance, ComponentItem,
};
use wasmtime::component::{
    Component, ComponentExportIndex, Instance, InstancePre, Linker, LinkerInstance, Val,
};
use wasmtime::{AsContextMut as _, Engine, Store, StoreContextMut, Trap};

use super::{
    Aftermath, Asker, Failure, LoadError, Loaded, PackEvent, PackHost, PackLimits, PackState,
    PackTrace, classify, hostcall_fuel, set_time, ticks, trapped,
};
use crate::grants::Package;
use crate::telemetry::Telemetry;

/// A pack another one calls.
struct Callee {
    package: Package,
    pre: InstancePre<PackState>,
    asker: Asker,
    limits: PackLimits,
    trace: Option<PackTrace>,
    telemetry: Telemetry,
}

/// An instance of a [`Callee`], kept by the instance that calls it.
pub(super) struct Callable {
    store: Store<PackState>,
    instance: Instance,
}

/// What [`PackHost::link_packs`] made.
pub(super) struct Linked {
    pub linker: Linker<PackState>,
    /// How many packs deep a call into the caller can go, itself included.
    pub depth: usize,
    /// The ids of the packages it calls.
    pub calls: Vec<String>,
}

impl PackHost {
    /// Takes the page's packages, in its order, unless a loaded one calls
    /// another that is not above it: its calls are linked for good.
    pub(super) fn declare_packs(&mut self, ids: Vec<String>) -> Result<(), String> {
        for (at, id) in ids.iter().enumerate() {
            let calls = self.packs.get(id).map_or(&[][..], |pack| &pack.calls);
            if let Some(gone) = calls.iter().find(|&c| !ids[..at].contains(c)) {
                return Err(format!(
                    "package \"{id}\" calls \"{gone}\", which is no longer above it in the \
                     page; restart gooey to load the page as it is now"
                ));
            }
        }
        self.declared = ids;
        Ok(())
    }

    /// The loaded packages above `id` in the page.
    fn above(&self, id: &str) -> impl Iterator<Item = (&String, &Loaded)> {
        let at = self.declared.iter().position(|d| d == id).unwrap_or(0);
        (self.declared[..at].iter()).filter_map(|id| Some((id, self.packs.get(id)?)))
    }

    /// A linker with each interface in `uses`, imports of `component`,
    /// linked to the loaded package that exports it.
    pub(super) fn link_packs(
        &self,
        source: &str,
        caller: &Package,
        component: &Component,
        uses: &[&str],
    ) -> Result<Linked, LoadError> {
        let invalid = |m: String| Err(LoadError::Invalid(format!("{source} {m}")));
        let ty = component.component_type();
        let mut linked = Linked {
            linker: self.linker.clone(),
            depth: 1,
            calls: Vec::new(),
        };
        for &interface in uses {
            let Some(ComponentItem::ComponentInstance(wants)) =
                ty.get_import(&self.engine, interface).map(|x| x.ty)
            else {
                return Err(LoadError::ForbiddenImport(interface.into()));
            };
            let offers: Vec<(&String, &Loaded, ComponentInstance)> = (self.above(&caller.id))
                .filter_map(|(id, pack)| Some((id, pack, offer(&self.engine, pack, interface)?)))
                .collect();
            let (id, pack, has) = match &offers[..] {
                [one] => one,
                [] => {
                    return invalid(format!(
                        "uses {interface}, which no package above it in the page offers; \
                         a package goes below the ones it uses, and two cannot use each other"
                    ));
                }
                [(a, ..), (b, ..), ..] => {
                    return invalid(format!(
                        "uses {interface}, which both \"{a}\" and \"{b}\" offer"
                    ));
                }
            };
            let callee = &pack.asker.package;
            if !self.gate.allows_pack(caller, callee) {
                return Err(LoadError::Refused(format!(
                    "{source} calls the package \"{id}\", which this package is not allowed to \
                     do; to allow it, start gooey with {}",
                    caller.flag(&format!("pack:{}", callee.word())),
                )));
            }
            if let Some(capability) = pack.needs.first() {
                return Err(LoadError::Refused(format!(
                    "{source} calls the package \"{id}\", which {}; a package that another one \
                     calls may reach nothing yet",
                    capability.does()
                )));
            }
            linked.calls.push((*id).clone());
            linked.depth = linked.depth.max(1 + pack.depth);
            let most = self.policy.limits.chain;
            if linked.depth > most {
                return invalid(format!(
                    "calls \"{id}\", which makes {} packages that call each other; \
                     there may be at most {most}",
                    linked.depth
                ));
            }
            let callee = Arc::new(Callee {
                package: callee.clone(),
                pre: pack.pre.clone(),
                asker: pack.asker.clone(),
                limits: self.policy.limits.clone(),
                trace: self.policy.trace.clone(),
                telemetry: self.policy.telemetry.clone(),
            });
            let mut into = (linked.linker.instance(interface))
                .map_err(|e| LoadError::Invalid(format!("{source}: {interface}: {e:#}")))?;
            link(&self.engine, interface, &wants, has, &callee, &mut into)
                .map_err(|rule| LoadError::Invalid(format!("{source} uses {interface}: {rule}")))?;
        }
        Ok(linked)
    }
}

/// Whether the import `name` of `ty` is more than types.
pub(super) fn has_functions(engine: &Engine, ty: &Type, name: &str) -> bool {
    match ty.get_import(engine, name).map(|x| x.ty) {
        Some(ComponentItem::ComponentInstance(i)) => i
            .exports(engine)
            .any(|(_, x)| !matches!(x.ty, ComponentItem::Type(_))),
        _ => true,
    }
}

/// The interface as `pack` exports it.
fn offer(engine: &Engine, pack: &Loaded, interface: &str) -> Option<ComponentInstance> {
    let ty = pack.pre.component().component_type();
    match ty.get_export(engine, interface)?.ty {
        ComponentItem::ComponentInstance(instance) => Some(instance),
        _ => None,
    }
}

/// Links each function the caller `wants` to the one the callee `has`,
/// which must have the same type: the values are passed on as they are.
fn link(
    engine: &Engine,
    interface: &str,
    wants: &ComponentInstance,
    has: &ComponentInstance,
    callee: &Arc<Callee>,
    into: &mut LinkerInstance<'_, PackState>,
) -> Result<(), String> {
    let id = &callee.package.id;
    let component = callee.pre.component();
    let at = component.get_export_index(None, interface);
    for (name, item) in wants.exports(engine) {
        let want = match item.ty {
            ComponentItem::ComponentFunc(f) => f,
            ComponentItem::Type(_) => continue,
            _ => {
                return Err(format!(
                    "{name} is not a function on plain values, which is all a pack may call \
                     another pack with"
                ));
            }
        };
        let found = has.get_export(engine, name).map(|x| x.ty);
        let Some(ComponentItem::ComponentFunc(found)) = found else {
            return Err(format!("\"{id}\" has no {name}"));
        };
        if !same_type(&want, &found) {
            return Err(format!(
                "{name} takes or gives something else in \"{id}\" than in the pack that calls it"
            ));
        }
        let export = component
            .get_export_index(at.as_ref(), name)
            .ok_or_else(|| format!("\"{id}\" has no {name}"))?;
        let (callee, full) = (callee.clone(), format!("{interface}#{name}"));
        into.func_new(name, move |caller, _, args, out| {
            callee.traced(&full, &export, caller, args, out)
        })
        .map_err(|e| format!("{e:#}"))?;
    }
    Ok(())
}

fn same_type(a: &ComponentFunc, b: &ComponentFunc) -> bool {
    a.async_() == b.async_() && a.params().eq(b.params()) && a.results().eq(b.results())
}

impl Callable {
    pub(super) fn leave_trace(&mut self) {
        self.store.data_mut().leave_trace();
    }
}

impl Callee {
    /// [`Callee::told`], in a span of its own below the call that makes it.
    fn traced(
        &self,
        name: &str,
        export: &ComponentExportIndex,
        mut caller: StoreContextMut<'_, PackState>,
        args: &[Val],
        out: &mut [Val],
    ) -> wasmtime::Result<()> {
        let within = caller.data().span.clone();
        let attributes = || {
            vec![
                KeyValue::new("gooey.package", self.package.id.clone()),
                KeyValue::new("gooey.package.digest", self.package.digest.clone()),
                KeyValue::new("gooey.function", name.to_owned()),
            ]
        };
        let Some(span) = self.telemetry.part(&within, "call package", attributes) else {
            return self.told(name, export, caller, args, out);
        };
        caller.data_mut().span = span.context().clone();
        let answer = self.told(name, export, caller.as_context_mut(), args, out);
        caller.data_mut().span = within;
        if answer.is_err() {
            span.failed("failed");
        }
        answer
    }

    /// [`Callee::call`], and the trace told of it.
    fn told(
        &self,
        name: &str,
        export: &ComponentExportIndex,
        mut caller: StoreContextMut<'_, PackState>,
        args: &[Val],
        out: &mut [Val],
    ) -> wasmtime::Result<()> {
        let Some(trace) = &self.trace else {
            return self.call(export, &mut caller, args, out);
        };
        let from = caller.data().asker.package.id.clone();
        let had = caller.get_fuel()?;
        let answer = self.call(export, &mut caller, args, out);
        trace.tell(&PackEvent {
            op: "pack",
            id: self.package.id.clone(),
            request: format!("{name:?} {args:?} from {from:?}"),
            answer: format!("{:?}", answer.as_ref().map(|()| &*out)),
            fuel: Some(had.saturating_sub(caller.get_fuel()?)),
        });
        answer
    }

    /// Runs one function for `caller`, with what is left of its fuel, time
    /// and memory. An error ends the caller's call too, and so its instance
    /// and this one.
    fn call(
        &self,
        export: &ComponentExportIndex,
        caller: &mut StoreContextMut<'_, PackState>,
        args: &[Val],
        out: &mut [Val],
    ) -> wasmtime::Result<()> {
        let fuel = caller.get_fuel()?;
        let time = (caller.data().until).saturating_duration_since(Instant::now());
        if time.is_zero() {
            return Err(Trap::Interrupt.into());
        }
        let mut to = match caller.data_mut().callees.remove(&self.package.id) {
            Some(mut kept) => {
                kept.store.set_fuel(fuel)?;
                set_time(&mut kept.store, ticks(time));
                kept.store.data().stderr.clear();
                if let Some(due) = caller.data().due {
                    kept.store.data_mut().wait_until(due);
                }
                kept.store.data_mut().span = caller.data().span.clone();
                kept
            }
            None => {
                let data = caller.data();
                let mut state = PackState::new(&self.limits, self.asker.clone(), data.due);
                state.limiter.together = data.limiter.together.clone();
                state.limiter.node = data.limiter.node.clone();
                state.span = data.span.clone();
                let mut store = Store::new(self.pre.engine(), state);
                store.limiter(|s| &mut s.limiter);
                store.set_hostcall_fuel(hostcall_fuel(&self.limits));
                store.set_fuel(fuel)?;
                set_time(&mut store, ticks(time));
                match self.pre.instantiate(&mut store) {
                    Ok(instance) => Callable { store, instance },
                    Err(e) => return Err(self.failed(&store, caller, e)),
                }
            }
        };
        let ran = (to.instance.get_func(&mut to.store, export))
            .ok_or_else(|| wasmtime::Error::msg("the function is gone"))
            .and_then(|f| f.call(&mut to.store, args, out));
        if let Err(e) = ran {
            return Err(self.failed(&to.store, caller, e));
        }
        caller.set_fuel(to.store.get_fuel()?)?;
        let kept = &mut caller.data_mut().callees;
        kept.insert(self.package.id.clone(), to);
        Ok(())
    }

    /// `e`, for the caller: a limit is the caller's own, and anything else
    /// says which package failed.
    fn failed(
        &self,
        store: &Store<PackState>,
        caller: &mut StoreContextMut<'_, PackState>,
        e: wasmtime::Error,
    ) -> wasmtime::Error {
        let _ = store.get_fuel().and_then(|left| caller.set_fuel(left));
        let after = Aftermath::of(store);
        let id = &self.package.id;
        let what = match classify(&e, after.refused_memory || after.refused_table) {
            Failure::OutOfFuel => return Trap::OutOfFuel.into(),
            Failure::TimedOut => return Trap::Interrupt.into(),
            Failure::OutOfMemory => {
                caller.data_mut().limiter.refused_memory = true;
                return wasmtime::Error::msg(format!("package \"{id}\" ran out of memory"));
            }
            Failure::Exit(n) => format!("exited with code {n}"),
            Failure::HostcallFuel => format!(
                "gave a result over {} bytes, counted as the host holds it",
                hostcall_fuel(&self.limits)
            ),
            Failure::Trapped(m) => trapped(&m, after.stderr.as_deref(), &self.limits),
        };
        wasmtime::Error::msg(format!("package \"{id}\": {what}"))
    }
}
