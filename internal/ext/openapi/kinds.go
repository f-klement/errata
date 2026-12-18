package openapi

import (
	"slices"
	"strings"
)

// kind is the OpenAPI object a place holds, where the plugin knows it
// from the place's position. It is the one record of where OpenAPI allows
// a $ref, for the path walk and the selectors alike: a $ref where the
// object's type allows none is followed by a resolver of every $ref and
// refused by a reader of OpenAPI's types, so it makes the rule unknown.
type kind uint8

const (
	kindNone          kind = iota // not known; a $ref follows the role's other rules
	kindPlain                     // a field of a known object, and all below it: no $ref
	kindDocument                  // the document's top
	kindServers                   // a list of Server Objects
	kindServer                    // a Server Object
	kindServerURL                 // a Server Object's url, which a client fills its variables into
	kindVariables                 // a Server Object's variables
	kindPaths                     // the document's paths
	kindPathItems                 // a map of names to Path Items: webhooks, components' pathItems
	kindPathItem                  // a Path Item, which may be a $ref
	kindOperations                // 3.2's additionalOperations
	kindOperation                 // an operation
	kindCallbacks                 // a map of names to callbacks
	kindCallback                  // a callback, which may be a $ref, of expressions to Path Items
	kindParameters                // a list of Parameters
	kindParameterMap              // components' parameters
	kindParameter                 // a Parameter, which may be a $ref
	kindRequestBodies             // components' requestBodies
	kindRequestBody               // a Request Body, which may be a $ref
	kindResponses                 // a map of status codes or names to Responses
	kindResponse                  // a Response, which may be a $ref
	kindHeaders                   // a map of names to Headers
	kindHeader                    // a Header, which may be a $ref
	kindContent                   // a map of media types to Media Type Objects
	kindMediaType                 // a Media Type Object, a $ref from 3.2
	kindLinks                     // a map of names to Links
	kindLink                      // a Link, which may be a $ref
	kindComponents                // the document's components
)

// shape is what OpenAPI's types say of one kind: whether a $ref may stand
// for it, and the kinds of its members and elements.
type shape struct {
	noRef    bool            // OpenAPI allows no $ref for it
	refSince int             // a $ref is allowed from OpenAPI 3.refSince on, when not 0
	closed   bool            // each member keys does not name is a plain field
	keys     map[string]kind // the kinds of its named members
	each     kind            // the kind of each other member, in a map of names
	item     kind            // the kind of each element, in a list
}

// shapes are the kinds' shapes, as OpenAPI 3.0, 3.1 and 3.2 define them.
// A Path Item's methods are operations too, each version's (methods).
var shapes = map[kind]shape{
	kindPlain: {noRef: true, closed: true, item: kindPlain},
	kindDocument: {noRef: true, keys: map[string]kind{
		"info": kindPlain, "externalDocs": kindPlain, "tags": kindPlain, "servers": kindServers,
		"paths": kindPaths, "webhooks": kindPathItems, "components": kindComponents,
		"host": kindPlain, "basePath": kindPlain, "schemes": kindPlain,
	}},
	kindServers:   {noRef: true, item: kindServer},
	kindServer:    {noRef: true, closed: true, keys: map[string]kind{"url": kindServerURL, "variables": kindVariables}},
	kindServerURL: {noRef: true, closed: true},
	kindVariables: {noRef: true, each: kindPlain},
	kindPaths:     {noRef: true, each: kindPathItem},
	kindPathItems: {noRef: true, each: kindPathItem},
	kindPathItem: {closed: true, keys: map[string]kind{
		"servers": kindServers, "parameters": kindParameters, "additionalOperations": kindOperations,
	}},
	kindOperations: {noRef: true, each: kindOperation},
	kindOperation: {noRef: true, closed: true, keys: map[string]kind{
		"servers": kindServers, "parameters": kindParameters, "requestBody": kindRequestBody,
		"responses": kindResponses, "callbacks": kindCallbacks,
	}},
	kindCallbacks:     {noRef: true, each: kindCallback},
	kindCallback:      {each: kindPathItem},
	kindParameters:    {noRef: true, item: kindParameter},
	kindParameterMap:  {noRef: true, each: kindParameter},
	kindParameter:     {keys: map[string]kind{"content": kindContent}},
	kindRequestBodies: {noRef: true, each: kindRequestBody},
	kindRequestBody:   {keys: map[string]kind{"content": kindContent}},
	kindResponses:     {noRef: true, each: kindResponse},
	kindResponse:      {keys: map[string]kind{"content": kindContent, "headers": kindHeaders, "links": kindLinks}},
	kindHeaders:       {noRef: true, each: kindHeader},
	kindHeader:        {keys: map[string]kind{"content": kindContent}},
	kindContent:       {noRef: true, each: kindMediaType},
	kindMediaType:     {noRef: true, refSince: 2},
	kindLinks:         {noRef: true, each: kindLink},
	kindLink:          {keys: map[string]kind{"server": kindServer}},
	kindComponents: {noRef: true, keys: map[string]kind{
		"responses": kindResponses, "parameters": kindParameterMap, "requestBodies": kindRequestBodies,
		"headers": kindHeaders, "callbacks": kindCallbacks, "pathItems": kindPathItems,
		"links": kindLinks, "mediaTypes": kindContent,
	}},
}

// swaggerKinds are the kinds Swagger 2.0 has as OpenAPI 3 does. Swagger's
// parameters, responses and headers differ, so below them the kind is not
// known.
var swaggerKinds = map[kind]bool{kindPlain: true, kindDocument: true, kindPaths: true, kindPathItem: true, kindOperation: true}

// childKind is the kind of the member k of a mapping of the kind at.
func (rd *reader) childKind(at kind, k string) kind {
	if at == kindPathItem && slices.Contains(methods(rd.v), k) {
		return kindOperation
	}
	s := shapes[at]
	c, ok := s.keys[k]
	switch {
	case ok:
	case s.each != kindNone && !strings.HasPrefix(k, "x-"):
		c = s.each
	case s.closed:
		c = kindPlain
	}
	return rd.inVersion(c)
}

// itemKind is the kind of an element of a list of the kind at.
func (rd *reader) itemKind(at kind) kind {
	return rd.inVersion(shapes[at].item)
}

// inVersion is k in the document's version: not known in Swagger 2.0 when
// Swagger's types differ from OpenAPI 3's.
func (rd *reader) inVersion(k kind) kind {
	if rd.v.major == 2 && !swaggerKinds[k] {
		return kindNone
	}
	return k
}

// noRef reports whether OpenAPI allows no $ref for an object of the kind
// k in the document's version.
func (rd *reader) noRef(k kind) bool {
	s := shapes[k]
	return s.noRef && (s.refSince == 0 || !rd.v.atLeast3(s.refSince))
}
